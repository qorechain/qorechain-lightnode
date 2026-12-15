package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/qorechain/qorechain-lightnode/internal/client"
	"github.com/qorechain/qorechain-lightnode/internal/config"
	"github.com/qorechain/qorechain-lightnode/internal/db"
	"github.com/qorechain/qorechain-lightnode/internal/delegation"
	"github.com/qorechain/qorechain-lightnode/internal/keyring"
	"github.com/qorechain/qorechain-lightnode/internal/lightclient"
	"github.com/qorechain/qorechain-lightnode/internal/netutil"
	"github.com/qorechain/qorechain-lightnode/internal/telemetry"
	"github.com/qorechain/qorechain-lightnode/internal/update"
)

const (
	lightnodeMsgTypeHeartbeat    = "/qorechain.lightnode.v1.MsgHeartbeat"
	lightnodeMsgTypeClaimRewards = "/qorechain.lightnode.v1.MsgClaimLightNodeRewards"
)

// Daemon orchestrates the light node subsystems.
type Daemon struct {
	cfg    config.Config
	logger *slog.Logger

	store       *db.DB
	chain       *client.Client
	keys        keyring.Backend
	signer      txSubmitter // nil when no signer is available; signerNote says why
	signerNote  string
	lc          *lightclient.LightClient
	telem       *telemetry.Manager
	delegations *delegation.Manager
	autoClaim   *delegation.AutoClaimer
	rebalancer  *delegation.Rebalancer

	restartExe string // set by the updater before it stops Run
}

// RestartError is what Run returns after the updater installed a new binary:
// the caller closes the daemon and execs Exe.
type RestartError struct{ Exe string }

func (e *RestartError) Error() string { return "restart into the updated binary " + e.Exe }

// New initializes all subsystems and returns a ready daemon.
func New(cfg config.Config) (*Daemon, error) {
	logger := buildLogger(cfg.LogLevel, cfg.LogFormat)

	// Open local database
	store, err := db.Open(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}

	lcdURL := cfg.APIAddr
	if lcdURL == "" {
		lcdURL = deriveLCDURL(cfg.RPCAddr)
	}
	// Licence, registration, rewards and the signer's account all come from
	// this endpoint; over plain http to another machine anyone on the path can
	// rewrite them.
	if u, err := url.Parse(lcdURL); err == nil && u.Scheme == "http" && !netutil.IsLoopbackHost(u.Hostname()) {
		logger.Warn("the chain REST endpoint is plain http to another machine: its answers can be altered in transit; use https", "api_addr", lcdURL)
	}

	// Chain client
	chain := client.New(cfg.RPCAddr, lcdURL)

	// Keyring backend
	keys, err := keyring.New(cfg.KeyringBackend, cfg.DataDir)
	if err != nil {
		store.Close()
		return nil, fmt.Errorf("initializing keyring: %w", err)
	}

	// The signer for on-chain messages. Native signing needs nothing outside
	// this binary and works on every platform; qorechaind, published for
	// linux/amd64 only, remains the fallback for nodes set up before v3.1.8
	// whose operator key lives in a qorechaind keyring.
	var signer txSubmitter
	var signerNote string
	if native, why := NativeSigner(cfg, keys, lcdURL); native != nil {
		native.SimulateFirst = true
		signer, signerNote = &nativeSubmitter{s: native, gas: gasFromConfig(cfg)}, "native"
	} else if cli, cliWhy := newCLISigner(cfg); cli != nil {
		signer, signerNote = cli, "qorechaind ("+why+")"
	} else {
		signerNote = why + "; " + cliWhy
	}

	// Light client
	lc, err := lightclient.New(chain, store, logger, cfg.WitnessAddrs)
	if err != nil {
		return nil, fmt.Errorf("light client: %w", err)
	}

	// Telemetry intervals
	intervals, err := parseIntervals(cfg.Telemetry)
	if err != nil {
		store.Close()
		return nil, fmt.Errorf("parsing telemetry intervals: %w", err)
	}
	telem := telemetry.NewManager(chain, store, logger, intervals)

	// Delegation manager - it reads staking rewards and delegations for the
	// operator's chain account. See delegatorAddress.
	delMgr := delegation.New(chain, store, logger, delegatorAddress(cfg, func() (string, error) {
		info, err := keys.Get(cfg.KeyName)
		if err != nil {
			return "", err
		}
		return info.Address, nil
	}))

	// Configure multi-validator split if provided
	if len(cfg.Delegation.Validators) > 0 {
		weights := cfg.Delegation.SplitWeights
		if len(weights) == 0 {
			// Equal weight for all validators
			weights = make([]int, len(cfg.Delegation.Validators))
			for i := range weights {
				weights[i] = 1
			}
		}
		_ = delMgr.SetSplit(cfg.Delegation.Validators, weights)
	}

	// Auto-claim of light node rewards (opt-in; claims only, never re-delegates)
	claimInterval, err := time.ParseDuration(cfg.Delegation.CompoundInterval)
	if err != nil || claimInterval <= 0 {
		claimInterval = 1 * time.Hour
	}
	minReward, _ := strconv.ParseInt(cfg.Delegation.MinRewardClaim, 10, 64)
	if minReward <= 0 {
		minReward = 1000000 // 1 QOR
	}

	// Rebalancer
	rebalancer := delegation.NewRebalancer(chain, delMgr, cfg.Delegation.MinReputation, logger)

	d := &Daemon{
		cfg:         cfg,
		logger:      logger,
		store:       store,
		chain:       chain,
		keys:        keys,
		signer:      signer,
		signerNote:  signerNote,
		lc:          lc,
		telem:       telem,
		delegations: delMgr,
		rebalancer:  rebalancer,
	}
	if cfg.OperatorAddress != "" {
		d.autoClaim = delegation.NewAutoClaimer(chain, d, cfg.OperatorAddress, claimInterval, minReward, logger)
	}
	return d, nil
}

// Run starts all subsystems and blocks until the context is cancelled or a
// termination signal is received.
func (d *Daemon) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Handle OS signals
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		select {
		case sig := <-sigCh:
			d.logger.Info("received signal, shutting down", "signal", sig)
			cancel()
		case <-ctx.Done():
		}
	}()

	d.logger.Info("starting QoreChain light node daemon",
		"node_type", d.cfg.NodeType,
		"version", d.cfg.Version,
		"chain_id", d.cfg.ChainID,
		"rpc", d.cfg.RPCAddr,
	)

	// 1. Start light client header sync
	go func() {
		if err := d.lc.Start(ctx); err != nil && ctx.Err() == nil {
			d.logger.Error("light client sync failed", "error", err)
		}
	}()

	// 2. Start telemetry collectors
	if d.cfg.Telemetry.Enabled {
		d.telem.Start(ctx)
	}

	// 3. Auto-claim of light node rewards, when asked for and possible
	if d.cfg.Delegation.AutoClaim || d.cfg.Delegation.AutoCompound {
		switch {
		case d.signer == nil:
			d.logger.Warn("auto-claim disabled: no signer", "reason", d.signerNote)
		case d.autoClaim == nil:
			d.logger.Warn("auto-claim disabled: operator_address is not set in config.toml")
		default:
			go func() {
				if err := d.autoClaim.Run(ctx); err != nil && ctx.Err() == nil {
					d.logger.Error("auto-claim failed", "error", err)
				}
			}()
		}
	}

	// 4. Periodic heartbeat submission
	go d.heartbeatLoop(ctx)

	// 5. Periodic delegation sync
	go d.delegationSyncLoop(ctx)

	// 6. Release updates
	base := os.Getenv("QORE_LIGHTNODE_UPDATE_BASE")
	if base == "" {
		base = update.DefaultBase
	}
	go update.Loop(ctx, &update.Updater{
		Base:    base,
		Network: update.Network(d.cfg.ChainID),
		Edition: d.cfg.NodeType,
		Current: d.cfg.Version,
	}, d.cfg.Update.Mode, d.logger, func(exe string) {
		d.restartExe = exe
		cancel()
	})

	// Block until shutdown
	<-ctx.Done()
	d.logger.Info("daemon shutting down")

	// Wait for telemetry collectors to finish
	if d.cfg.Telemetry.Enabled {
		d.telem.Wait()
	}

	// Written before cancel, read after Done: the close orders the two.
	if d.restartExe != "" {
		return &RestartError{Exe: d.restartExe}
	}
	return nil
}

// Close releases daemon resources.
func (d *Daemon) Close() error {
	return d.store.Close()
}

// Store returns the local database.
func (d *Daemon) Store() *db.DB {
	return d.store
}

// Chain returns the chain client.
func (d *Daemon) Chain() *client.Client {
	return d.chain
}

// Keys returns the keyring backend.
func (d *Daemon) Keys() keyring.Backend {
	return d.keys
}

// LightClient returns the light client instance.
func (d *Daemon) LightClient() *lightclient.LightClient {
	return d.lc
}

// Delegations returns the delegation manager.
func (d *Daemon) Delegations() *delegation.Manager {
	return d.delegations
}

// Cfg returns the daemon configuration.
func (d *Daemon) Cfg() config.Config {
	return d.cfg
}

// Logger returns the daemon logger.
func (d *Daemon) Logger() *slog.Logger {
	return d.logger
}

// SubmitLightNodeTx implements delegation.TxSubmitter on top of the signer.
func (d *Daemon) SubmitLightNodeTx(ctx context.Context, txArgs ...string) (string, error) {
	if d.signer == nil {
		return "", fmt.Errorf("no signer: %s", d.signerNote)
	}
	keyName := d.cfg.Heartbeat.KeyName
	if keyName == "" {
		keyName = d.cfg.KeyName
	}
	res, err := d.signer.Submit(ctx, keyName, d.cfg.KeyName, txArgs...)
	if err != nil {
		return "", err
	}
	return res.TxHash, nil
}

// Signer reports whether on-chain submission is possible, and why not.
func (d *Daemon) Signer() (ok bool, reason string) {
	return d.signer != nil, d.signerNote
}

// LicenceSource says where a lightnode_operator licence comes from on chainID.
// Mainnet licences are bought on the dashboard (Tools -> Light Node, for the
// operator's own address); testnet licences are free, requested on the same
// tab with the testnet selected and granted on chain within minutes (since
// 2026-10-25; before that they were granted by hand on request).
func LicenceSource(chainID string) string {
	if chainID == "qorechain-vladi" {
		return "buy one at https://dashboard.qorechain.io -> Tools -> Light Node, for this address"
	}
	return "testnet licences are free: request one at https://dashboard.qorechain.io -> Tools -> Light Node with the testnet selected, for this address; it is granted within minutes"
}

// LicenceGate is what the node tells an operator whose account cannot register
// yet. The chain refuses a registration without an active lightnode_operator
// licence, so the node says so before anyone builds a transaction that would
// be refused, and says where the licence comes from.
func LicenceGate(chainID, operator string, lic client.LicenseStatus) (blocked bool, message string) {
	switch {
	case !lic.Found:
		return true, fmt.Sprintf("operator address %s has no lightnode_operator licence: %s. "+
			"Register works once the grant is on chain.", operator, LicenceSource(chainID))
	case lic.Expired():
		return true, fmt.Sprintf("operator address %s holds a lightnode_operator licence that expired at height %d; "+
			"renew it before registering (%s).", operator, lic.ExpiresAt, LicenceSource(chainID))
	case !lic.Active:
		return true, fmt.Sprintf("operator address %s holds a lightnode_operator licence that is suspended; "+
			"contact nodes@qorechain.io before registering.", operator)
	}
	return false, ""
}

// heartbeatLoop keeps a registered node alive on chain.
//
// The chain marks a node inactive after heartbeat_interval + grace blocks
// without a heartbeat and refuses one sent sooner than heartbeat_interval
// blocks after the previous. Pacing therefore follows the chain's own record
// of the last heartbeat rather than a counter in this process, so a restart
// neither doubles up nor waits a whole interval.
//
// An unregistered node does not heartbeat; it reports, at each check, why it
// cannot: no licence (with where to get one), or licensed but not registered.
func (d *Daemon) heartbeatLoop(ctx context.Context) {
	hb := d.cfg.Heartbeat
	if !hb.Enabled {
		d.logger.Info("on-chain heartbeats disabled in config ([heartbeat] enabled = false)")
		return
	}
	if d.signer == nil {
		d.logger.Warn("on-chain heartbeats disabled: no signer", "reason", d.signerNote,
			"note", "a registered node is marked inactive without heartbeats")
		return
	}
	if d.cfg.OperatorAddress == "" {
		d.logger.Warn("on-chain heartbeats disabled: operator_address is not set in config.toml")
		return
	}

	check, err := time.ParseDuration(hb.CheckInterval)
	if err != nil || check <= 0 {
		check = 60 * time.Second
	}
	intervalBlocks := hb.IntervalBlocks
	if intervalBlocks <= 0 {
		intervalBlocks = 1000
	}
	pacer := newHeartbeatPacer(intervalBlocks, check)
	if pacer.intervalBlocks != intervalBlocks || pacer.check != check {
		d.logger.Warn("heartbeat pacing raised to the minimum",
			"interval_blocks", pacer.intervalBlocks, "check_interval", pacer.check)
	}
	check = pacer.check

	var lastState string // last reason logged, so a steady state is not repeated every tick
	report := func(state, msg string, args ...any) {
		if state == lastState {
			return
		}
		lastState = state
		d.logger.Warn(msg, args...)
	}

	// tick sends the heartbeat if it is due and returns how long to wait
	// before the next check.
	tick := func() time.Duration {
		h := d.lc.LatestHeight()
		if h == 0 {
			return check
		}
		// The synced height trails the chain by a few blocks; pace by the tip.
		if tip, err := d.lc.Tip(ctx); err == nil {
			h = nearSynced(h, tip)
		}
		registered, node, err := d.chain.LightNodeRegistration(ctx, d.cfg.OperatorAddress)
		if err != nil {
			report("query-error", "heartbeat: cannot read the node record", "error", err)
			return minHeartbeatCheck // usually a passing timeout; do not lose a whole check to it
		}
		if !registered {
			lic, err := d.chain.LicenseCheck(ctx, d.cfg.OperatorAddress, client.FeatureLightNodeOperator)
			if err != nil {
				report("licence-error", "heartbeat: cannot check the licence", "error", err)
				return check
			}
			if blocked, msg := LicenceGate(d.cfg.ChainID, d.cfg.OperatorAddress, lic); blocked {
				report("no-licence", "node not registered: "+msg)
				return check
			}
			report("unregistered", "node not registered: licence is active, run `register`",
				"operator", d.cfg.OperatorAddress)
			return check
		}
		lastState = ""

		if now := time.Now(); pacer.intervalStale(now) {
			if params, err := d.chain.LightNodeParams(ctx); err == nil {
				pacer.intervalRead(now)
				if pacer.setInterval(params.HeartbeatInterval) {
					d.logger.Info("heartbeat interval taken from the chain", "blocks", pacer.intervalBlocks)
				}
			}
		}
		pacer.registeredAt(node.LightNode.RegisteredAt, h)
		due, err := pacer.due(h, node.LightNode.LastHeartbeat, time.Now())
		if err != nil {
			report("bad-record", "heartbeat: not submitting, the node record cannot be trusted", "error", err)
			return check
		}
		if !due {
			return pacer.nextCheck(h, node.LightNode.LastHeartbeat)
		}
		res, err := d.signer.Submit(ctx, d.heartbeatKey(), d.cfg.KeyName, "lightnode", "heartbeat")
		if err != nil {
			if wait, early := pacer.refusedEarly(err); early {
				return wait
			}
			wait := pacer.failed(time.Now(), err)
			d.logger.Warn("heartbeat failed", "error", err, "next_attempt_in", wait)
			if strings.Contains(err.Error(), "insufficient funds") {
				d.checkFeeBalance(ctx, pacer.intervalBlocks)
			}
			return wait
		}
		h = nearSynced(h, res.Height) // the block it is in, when the signer says
		pacer.submitted(h)
		d.logger.Info("heartbeat in a block", "tx_hash", res.TxHash, "height", h)
		d.checkFeeBalance(ctx, pacer.intervalBlocks)
		return check
	}

	// A node earns nothing before its first heartbeat: check as soon as the
	// first header is synced.
	if !awaitHeight(ctx, d.lc.LatestHeight, 2*time.Second) {
		return
	}
	timer := time.NewTimer(tick())
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			timer.Reset(tick())
		}
	}
}

// feeWarnDays is how many days of heartbeat fees the operator account should
// hold. Below it the node warns after every heartbeat; at zero the chain
// refuses the next heartbeat ("insufficient funds") and, 1,100 blocks after the
// last one, marks the node inactive, which then lowers its uptime.
const feeWarnDays = 3

// checkFeeBalance warns when the operator account's spendable balance covers
// fewer than feeWarnDays of heartbeats. Rewards are not counted: they are paid
// only when claimed, and auto-claim waits for min_reward_claim.
func (d *Daemon) checkFeeBalance(ctx context.Context, intervalBlocks int64) {
	fee := d.heartbeatFee()
	if fee == 0 || d.cfg.OperatorAddress == "" {
		return
	}
	spendable, err := d.chain.SpendableUqor(ctx, d.cfg.OperatorAddress)
	if err != nil {
		return
	}
	blockTime, err := d.chain.BlockTimeSeconds(ctx, 100)
	if err != nil || blockTime <= 0 {
		return
	}
	perDay := 86400 / (float64(intervalBlocks) * blockTime)
	left := spendable / fee
	days := float64(left) / perDay
	if days >= feeWarnDays {
		return
	}
	d.logger.Warn("the operator account is running out of fee money: send it QOR or the node stops heartbeating and goes inactive",
		"operator", d.cfg.OperatorAddress,
		"spendable_uqor", spendable,
		"fee_per_heartbeat_uqor", fee,
		"heartbeats_left", left,
		"days_left", fmt.Sprintf("%.1f", days),
		"needed_per_day_uqor", uint64(math.Ceil(perDay*float64(fee))),
	)
}

// heartbeatFee is what one heartbeat costs, in uqor: the native signer's next
// limit at its gas price, or the qorechaind fallback's configured fees.
func (d *Daemon) heartbeatFee() uint64 {
	if n, ok := d.signer.(*nativeSubmitter); ok {
		return n.FeePerTx("lightnode heartbeat")
	}
	f, _ := strconv.ParseUint(strings.TrimSuffix(d.cfg.Heartbeat.Fees, "uqor"), 10, 64)
	return f
}

func (d *Daemon) heartbeatKey() string {
	if d.cfg.Heartbeat.KeyName != "" {
		return d.cfg.Heartbeat.KeyName
	}
	return d.cfg.KeyName
}

// toTCP gives qorechaind's --node flag an address it can dial.
//
// A plain http:// address becomes tcp://, the cosmos CLI's own spelling. An
// https:// address is passed through unchanged: qorechaind speaks TLS to it,
// and rewriting it to tcp:// dropped the TLS and the port, so
// https://rpc.qore.host became tcp://rpc.qore.host, which qorechaind refuses.
// Every heartbeat and claim from a node pointed at the public RPC failed that
// way until v3.1.7; it went unseen only because no node was registered yet.
// QorechaindNode is toTCP for callers outside the daemon, such as the
// commands `register` prints for the operator to run.
func QorechaindNode(addr string) string { return toTCP(addr) }

func toTCP(addr string) string {
	if strings.HasPrefix(addr, "http://") {
		return "tcp://" + strings.TrimPrefix(addr, "http://")
	}
	return addr
}

// delegationSyncLoop periodically syncs delegation state from chain.
func (d *Daemon) delegationSyncLoop(ctx context.Context) {
	// Sync once at start: the ticker's first tick is five minutes away, and
	// until it fires /api/delegation answered null on a freshly started node.
	if err := d.delegations.SyncDelegations(ctx); err != nil {
		d.logger.Warn("delegation sync failed", "error", err)
	}

	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	reported := make(map[string]time.Time)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := d.delegations.SyncDelegations(ctx); err != nil {
				d.logger.Warn("delegation sync failed", "error", err)
			}
			// Check rebalance alerts if enabled
			if d.cfg.Delegation.RebalanceEnabled {
				alerts, err := d.rebalancer.Check(ctx)
				if err != nil {
					d.logger.Warn("rebalance check failed", "error", err)
					continue
				}
				d.reportAlerts(alerts, reported)
			}
		}
	}
}

// alertRepeat is how often an alert that is still true is logged again.
const alertRepeat = time.Hour

// reportAlerts logs an alert when it appears, again every alertRepeat while it
// lasts, and once when it clears. The check runs every five minutes; logging
// every result buried the one line that mattered.
func (d *Daemon) reportAlerts(alerts []delegation.RebalanceAlert, reported map[string]time.Time) {
	now := time.Now()
	seen := make(map[string]bool, len(alerts))
	for _, a := range alerts {
		k := a.Key()
		seen[k] = true
		if last, ok := reported[k]; ok && now.Sub(last) < alertRepeat {
			continue
		}
		reported[k] = now
		attrs := []any{"reason", a.Reason, "detail", a.Detail}
		if a.Validator != "" {
			attrs = append(attrs, "validator", a.Validator)
		}
		d.logger.Warn("delegation alert", attrs...)
	}
	for k := range reported {
		if !seen[k] {
			delete(reported, k)
			d.logger.Info("delegation alert cleared", "alert", k)
		}
	}
}

func deriveLCDURL(rpcAddr string) string { return client.DeriveLCDURL(rpcAddr) }

// parseIntervals converts config string durations to telemetry intervals.
func parseIntervals(cfg config.TelemetryConfig) (telemetry.Intervals, error) {
	valInt, err := time.ParseDuration(cfg.ValidatorInterval)
	if err != nil {
		return telemetry.Intervals{}, fmt.Errorf("validator_interval: %w", err)
	}
	netInt, err := time.ParseDuration(cfg.NetworkInterval)
	if err != nil {
		return telemetry.Intervals{}, fmt.Errorf("network_interval: %w", err)
	}
	brInt, err := time.ParseDuration(cfg.BridgeInterval)
	if err != nil {
		return telemetry.Intervals{}, fmt.Errorf("bridge_interval: %w", err)
	}
	tokInt, err := time.ParseDuration(cfg.TokenomicsInterval)
	if err != nil {
		return telemetry.Intervals{}, fmt.Errorf("tokenomics_interval: %w", err)
	}
	return telemetry.Intervals{
		Validator:  valInt,
		Network:    netInt,
		Bridge:     brInt,
		Tokenomics: tokInt,
	}, nil
}

// buildLogger creates a structured logger based on config.
func buildLogger(level, format string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: lvl}

	var handler slog.Handler
	if strings.ToLower(format) == "json" {
		handler = slog.NewJSONHandler(os.Stderr, opts)
	} else {
		handler = slog.NewTextHandler(os.Stderr, opts)
	}

	return slog.New(handler)
}

// delegatorAddress is the chain account whose staking rewards and delegations
// the node reports. It is operator_address, the funded account the node acts
// for; every other part of the daemon already uses it. It used to be the
// address of the keyring key, which for a post-quantum key is not a chain
// account, so /api/rewards had no staking_rewards and /api/delegation came
// back null for an operator holding real stake. The key's address stays as a
// fallback for a node configured before operator_address existed.
func delegatorAddress(cfg config.Config, keyAddress func() (string, error)) string {
	if cfg.OperatorAddress != "" {
		return cfg.OperatorAddress
	}
	if addr, err := keyAddress(); err == nil {
		return addr
	}
	return ""
}
