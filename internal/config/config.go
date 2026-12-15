package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Config defines the light node configuration.
type Config struct {
	// Node identity
	NodeType string `toml:"node_type"` // "sx" or "ux"
	Version  string `toml:"version"`

	// Chain connection
	ChainID  string `toml:"chain_id"`
	RPCAddr  string `toml:"rpc_addr"`
	GRPCAddr string `toml:"grpc_addr"`

	// Light client
	TrustPeriod   string   `toml:"trust_period"` // e.g. "168h" (7 days)
	TrustHeight   int64    `toml:"trust_height"`
	TrustHash     string   `toml:"trust_hash"`
	MaxClockDrift string   `toml:"max_clock_drift"` // e.g. "10s"
	PrimaryAddr   string   `toml:"primary_addr"`    // primary RPC for light client
	WitnessAddrs  []string `toml:"witness_addrs"`   // witness RPCs

	// Storage
	DataDir string `toml:"data_dir"` // default ~/.qorechain-lightnode

	// Keyring
	KeyringBackend string `toml:"keyring_backend"` // "file" or "os"
	KeyName        string `toml:"key_name"`

	// OperatorAddress is the funded chain account (qor1...) this node is
	// registered from and receives rewards on. The node's own Dilithium-5 key
	// has no address of its own: on this chain a post-quantum key is attached
	// to an account, it does not make one. Create the account with qorechaind,
	// fund it, register the node's key on it, and put the address here.
	OperatorAddress string `toml:"operator_address"`
	APIAddr         string `toml:"api_addr"` // REST/LCD endpoint; empty = derived from rpc_addr (port 1317, or rpc. -> api.)

	// Staking & Delegation
	Delegation DelegationConfig `toml:"delegation"`

	// Telemetry
	Telemetry TelemetryConfig `toml:"telemetry"`

	// Dashboard (UX only)
	Dashboard DashboardConfig `toml:"dashboard"`

	// Heartbeat (on-chain liveness)
	Heartbeat HeartbeatConfig `toml:"heartbeat"`

	// Release updates
	Update UpdateConfig `toml:"update"`

	// Logging
	LogLevel  string `toml:"log_level"`  // debug, info, warn, error
	LogFormat string `toml:"log_format"` // text, json
}

// HeartbeatConfig controls on-chain liveness heartbeats. The chain is
// PQC-required: every cosmos tx needs a Dilithium-5 hybrid signature. Rather
// than re-implement the full protobuf-tx + hybrid-signing stack inside this
// minimal-dependency client, the daemon delegates heartbeats to the qorechaind
// CLI's proven "generate-only -> pqc cosign -> broadcast" pipeline. If no
// qorechaind binary is configured, on-chain heartbeats are skipped and the node
// still runs light-client sync, telemetry and the dashboard.
type HeartbeatConfig struct {
	Enabled        bool   `toml:"enabled"`         // submit on-chain heartbeats
	CheckInterval  string `toml:"check_interval"`  // how often to check if a heartbeat is due, e.g. "60s"
	IntervalBlocks int64  `toml:"interval_blocks"` // blocks between heartbeats until the chain's heartbeat_interval has been read; the chain's value then applies
	QorechaindPath string `toml:"qorechaind_path"` // path to the qorechaind binary; empty = look up "qorechaind" on PATH
	QorechaindHome string `toml:"qorechaind_home"` // qorechaind home holding the operator key + pqc/<key>.dilithium; empty = ~/.qorechaind
	KeyringBackend string `toml:"keyring_backend"` // qorechaind keyring backend (defaults to the top-level keyring_backend)
	KeyName        string `toml:"key_name"`        // qorechaind key holding the operator account (defaults to the top-level key_name)
	Fees           string `toml:"fees"`            // e.g. "50000uqor"
	Gas            string `toml:"gas"`             // e.g. "300000"
}

// DelegationConfig defines staking configuration.
type DelegationConfig struct {
	AutoClaim        bool     `toml:"auto_claim"`        // claim accrued light node rewards into the operator wallet automatically
	AutoCompound     bool     `toml:"auto_compound"`     // older name for auto_claim; the node never re-delegated and does not now
	CompoundInterval string   `toml:"compound_interval"` // how often to check, e.g. "1h"
	MinRewardClaim   string   `toml:"min_reward_claim"`  // minimum uqor to trigger claim
	Validators       []string `toml:"validators"`        // validator addresses
	SplitWeights     []int    `toml:"split_weights"`     // weights for multi-validator split
	RebalanceEnabled bool     `toml:"rebalance_enabled"`
	MinReputation    float64  `toml:"min_reputation"` // minimum reputation score
}

// TelemetryConfig defines monitoring intervals.
type TelemetryConfig struct {
	Enabled            bool   `toml:"enabled"`
	ValidatorInterval  string `toml:"validator_interval"`  // e.g. "30s"
	NetworkInterval    string `toml:"network_interval"`    // e.g. "15s"
	BridgeInterval     string `toml:"bridge_interval"`     // e.g. "60s"
	TokenomicsInterval string `toml:"tokenomics_interval"` // e.g. "60s"
}

// DashboardConfig defines UX dashboard settings.
type DashboardConfig struct {
	Enabled  bool   `toml:"enabled"`
	BindAddr string `toml:"bind_addr"` // e.g. ":8420"

	// Token, when set, is required as `Authorization: Bearer <token>` on every
	// /api route and on /ws. Empty means no check, which is the right default
	// for the loopback-only bind this node ships with.
	//
	// Set it whenever the dashboard is reachable from anywhere but this
	// machine. QoreX has always sent this header when its pairing record has a
	// token; until v3.1.5 nothing here read it, so a token set in the wallet
	// bought the operator no protection at all.
	Token string `toml:"token"`
}

// UpdateConfig controls how the node follows new releases.
//
// Mode is "auto" (announce and install signed releases, then restart),
// "notify" (announce only) or "off". Empty means auto, so a config written by
// an older version follows releases too. A node in a container, or whose
// binary it cannot write, only announces whatever the mode.
type UpdateConfig struct {
	Mode string `toml:"mode"`
}

// DefaultConfig returns a configuration with sensible defaults.
func DefaultConfig() Config {
	return Config{
		NodeType:       "sx",
		Version:        "3.1.16",
		ChainID:        "qorechain-diana",
		RPCAddr:        "http://localhost:26657",
		GRPCAddr:       "localhost:9090",
		TrustPeriod:    "168h",
		MaxClockDrift:  "10s",
		PrimaryAddr:    "http://localhost:26657",
		DataDir:        defaultDataDir(),
		KeyringBackend: "file",
		KeyName:        "operator",
		Delegation: DelegationConfig{
			// Off: claiming spends the operator's fee balance and needs the
			// qorechaind signer; an operator turns it on knowingly.
			AutoClaim:        false,
			AutoCompound:     false,
			CompoundInterval: "1h",
			MinRewardClaim:   "1000000", // 1 QOR
			RebalanceEnabled: true,
			MinReputation:    0.5,
		},
		Telemetry: TelemetryConfig{
			Enabled:            true,
			ValidatorInterval:  "30s",
			NetworkInterval:    "15s",
			BridgeInterval:     "60s",
			TokenomicsInterval: "60s",
		},
		Dashboard: DashboardConfig{
			Enabled: false,
			// Loopback, not ":8420". An empty host binds every interface, and the
			// dashboard has no authentication: config, delegations and rewards
			// would be readable by anyone who can reach the host. An operator who
			// wants network access sets it explicitly, which is a decision rather
			// than a default.
			BindAddr: "127.0.0.1:8420",
		},
		Heartbeat: HeartbeatConfig{
			// On: a registered node that does not heartbeat is marked inactive
			// by the chain within 1,100 blocks. The loop needs qorechaind (on
			// PATH or at qorechaind_path) and operator_address; without them it
			// says so once and stays off rather than failing the start.
			Enabled:        true,
			CheckInterval:  "60s",
			IntervalBlocks: 1000, // matches the chain's default heartbeat_interval param
			Fees:           "50000uqor",
			Gas:            "300000",
		},
		Update:    UpdateConfig{Mode: "auto"},
		LogLevel:  "info",
		LogFormat: "text",
	}
}

func defaultDataDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".qorechain-lightnode")
}

// configFileMode is the only mode config.toml is kept at: it holds the
// dashboard bearer token, which must not be readable by other local users.
const configFileMode os.FileMode = 0o600

// TightenPermissions makes an existing config file readable by its owner
// only. Files written by earlier releases were created 0644. It is best
// effort: a read-only mount cannot be changed, and the node still starts.
func TightenPermissions(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.Mode().Perm()&0o077 == 0 {
		return nil
	}
	return os.Chmod(path, configFileMode)
}

// Load reads config from a TOML file.
func Load(path string) (Config, error) {
	cfg := DefaultConfig()
	_ = TightenPermissions(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("reading config: %w", err)
	}
	if _, err := toml.Decode(string(data), &cfg); err != nil {
		return cfg, fmt.Errorf("parsing config: %w", err)
	}
	applyEnv(&cfg)
	if cfg.OperatorAddress != "" {
		if err := ValidateOperatorAddress(cfg.OperatorAddress); err != nil {
			return cfg, fmt.Errorf("config operator_address: %w", err)
		}
	}
	return cfg, nil
}

// Save writes config to a TOML file.
func Save(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, configFileMode)
	if err != nil {
		return err
	}
	defer f.Close()
	// OpenFile applies the mode only when it creates the file; an existing
	// file keeps whatever mode it had.
	if err := f.Chmod(configFileMode); err != nil {
		return err
	}
	return toml.NewEncoder(f).Encode(cfg)
}

// RPCAddrEnv overrides rpc_addr (and, when it matched, primary_addr) from the
// environment. It is what docker-compose.yml sets; it had been documented as
// honoured for several releases while nothing read it.
const RPCAddrEnv = "QORECHAIN_RPC_ADDR"

func applyEnv(cfg *Config) {
	if v := os.Getenv(RPCAddrEnv); v != "" {
		if cfg.PrimaryAddr == "" || cfg.PrimaryAddr == cfg.RPCAddr {
			cfg.PrimaryAddr = v
		}
		cfg.RPCAddr = v
	}
}
