package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/qorechain/qorechain-lightnode/internal/chaintx"
	"github.com/qorechain/qorechain-lightnode/internal/client"
	"github.com/qorechain/qorechain-lightnode/internal/config"
	"github.com/qorechain/qorechain-lightnode/internal/daemon"
	"github.com/qorechain/qorechain-lightnode/internal/keyring"
	"github.com/qorechain/qorechain-lightnode/internal/pqc"
)

// statusCmd prints node and light client status.
func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show node and light client sync status",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			d, err := daemon.New(cfg)
			if err != nil {
				return err
			}
			defer d.Close()

			ctx := context.Background()
			status, err := d.Chain().NodeStatus(ctx)
			if err != nil {
				return fmt.Errorf("querying node status: %w", err)
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintf(w, "Chain ID:\t%s\n", status.Result.NodeInfo.Network)
			fmt.Fprintf(w, "Node Version:\t%s\n", status.Result.NodeInfo.Version)
			fmt.Fprintf(w, "Latest Height:\t%s\n", status.Result.SyncInfo.LatestBlockHeight)
			fmt.Fprintf(w, "Latest Time:\t%s\n", status.Result.SyncInfo.LatestBlockTime)
			fmt.Fprintf(w, "Catching Up:\t%v\n", status.Result.SyncInfo.CatchingUp)
			fmt.Fprintf(w, "LC Synced Height:\t%d\n", d.LightClient().LatestHeight())
			fmt.Fprintf(w, "LC Syncing:\t%v\n", d.LightClient().IsSyncing())
			if ok, reason := d.Signer(); ok {
				fmt.Fprintf(w, "Signer:\t%s\n", reason)
			} else {
				fmt.Fprintf(w, "Signer:\tunavailable (%s)\n", reason)
			}
			if cfg.OperatorAddress == "" {
				fmt.Fprintf(w, "Operator:\tnot set (operator_address in config.toml)\n")
			} else {
				fmt.Fprintf(w, "Operator:\t%s\n", cfg.OperatorAddress)
				lic, err := d.Chain().LicenseCheck(ctx, cfg.OperatorAddress, client.FeatureLightNodeOperator)
				switch {
				case err != nil:
					fmt.Fprintf(w, "Licence:\tunknown (%v)\n", err)
				case !lic.Found:
					fmt.Fprintf(w, "Licence:\tnone - %s\n", daemon.LicenceSource(cfg.ChainID))
				case lic.Expired():
					fmt.Fprintf(w, "Licence:\texpired at height %d - %s\n", lic.ExpiresAt, daemon.LicenceSource(cfg.ChainID))
				case !lic.Active:
					fmt.Fprintf(w, "Licence:\tsuspended\n")
				default:
					fmt.Fprintf(w, "Licence:\tactive\n")
				}
				registered, node, err := d.Chain().LightNodeRegistration(ctx, cfg.OperatorAddress)
				switch {
				case err != nil:
					fmt.Fprintf(w, "Registration:\tunknown (%v)\n", err)
				case !registered:
					fmt.Fprintf(w, "Registration:\tnot registered (run: %s register)\n", Binary)
				default:
					fmt.Fprintf(w, "Registration:\t%s\n", registrationLine(node.LightNode, lightNodeParams(ctx, d.Chain())))
				}
			}
			w.Flush()
			return nil
		},
	}
}

// keysCmd provides key management subcommands.
func keysCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "Manage keyring",
	}
	cmd.AddCommand(keysCreateCmd(), keysListCmd(), keysShowCmd(), keysImportCmd(), keysExportCmd(), keysAddOperatorCmd(), keysRotatePQCCmd())
	return cmd
}

func keysCreateCmd() *cobra.Command {
	var keyType string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a new key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			keys, err := keyring.New(cfg.KeyringBackend, cfg.DataDir)
			if err != nil {
				return err
			}
			info, err := keys.Create(args[0], keyring.KeyType(keyType))
			if err != nil {
				return fmt.Errorf("creating key: %w", err)
			}
			fmt.Printf("Name:       %s\n", info.Name)
			fmt.Printf("Type:       %s\n", info.Type)
			fmt.Printf("Public key: %s\n", hex.EncodeToString(info.PubKey))
			fmt.Println()
			fmt.Println(noAddressNote)
			return nil
		},
	}
	cmd.Flags().StringVar(&keyType, "type", "dilithium5", "key type (currently supported: dilithium5)")
	return cmd
}

func keysListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all keys",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			keys, err := keyring.New(cfg.KeyringBackend, cfg.DataDir)
			if err != nil {
				return err
			}
			list, err := keys.List()
			if err != nil {
				return err
			}
			if len(list) == 0 {
				fmt.Println("No keys found.")
				return nil
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintf(w, "NAME\tTYPE\tADDRESS\tPUBLIC KEY\n")
			for _, k := range list {
				addr := k.Address
				if addr == "" {
					addr = "-"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", k.Name, k.Type, addr, abbreviateHex(k.PubKey))
			}
			w.Flush()
			fmt.Println()
			fmt.Println(noAddressNote)
			return nil
		},
	}
}

// noAddressNote explains the one thing every new operator trips over: the
// node's post-quantum key is not an account, so it has no address.
const noAddressNote = `A Dilithium-5 key has no chain address of its own. On QoreChain a post-quantum
key is attached to an account, it does not make one. Your operator address is the
funded qor1... account you register the node from. Store its key with
"keys add-operator --recover" (or "keys add-operator" for a new account), which
also sets operator_address; "register" then attaches this key to it.`

func abbreviateHex(b []byte) string {
	if len(b) == 0 {
		return "-"
	}
	h := hex.EncodeToString(b)
	if len(h) <= 24 {
		return h
	}
	return h[:12] + "..." + h[len(h)-8:]
}

func keysShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <name>",
		Short: "Show a key's type and full public key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			keys, err := keyring.New(cfg.KeyringBackend, cfg.DataDir)
			if err != nil {
				return err
			}
			info, err := keys.Get(args[0])
			if err != nil {
				return err
			}
			fmt.Printf("Name:       %s\n", info.Name)
			fmt.Printf("Type:       %s\n", info.Type)
			if info.Address != "" {
				fmt.Printf("Address:    %s\n", info.Address)
			}
			fmt.Printf("Public key: %s\n", hex.EncodeToString(info.PubKey))
			return nil
		},
	}
}

func keysImportCmd() *cobra.Command {
	var keyType, keyFile string
	var unsafeArgv bool
	cmd := &cobra.Command{
		Use:   "import <name>",
		Short: "Import a private key (hex) from standard input or --key-file",
		Long: `Import a hex-encoded private key under <name>.

The key is read from standard input, or from --key-file (a file only you can
read). It is not taken from the command line: arguments are visible to every
user of the machine in the process list (/proc/<pid>/cmdline, ps) and are kept
in the shell's history. --unsafe-argv accepts the old form, import <name> <hex>,
for scripts that cannot change yet.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var hexKey string
			switch {
			case len(args) == 2:
				if !unsafeArgv {
					return fmt.Errorf("the private key is not accepted on the command line, where other users and the shell history can read it: " +
						"pipe it on standard input or pass --key-file (or add --unsafe-argv to accept the risk)")
				}
				fmt.Fprintln(cmd.ErrOrStderr(), "warning: the private key was passed on the command line; it may be in the process list and your shell history")
				hexKey = args[1]
			case keyFile != "":
				b, err := os.ReadFile(keyFile)
				if err != nil {
					return fmt.Errorf("reading --key-file: %w", err)
				}
				hexKey = string(b)
			default:
				b, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 1<<16))
				if err != nil {
					return fmt.Errorf("reading the key from standard input: %w", err)
				}
				hexKey = string(b)
			}
			hexKey = strings.TrimSpace(hexKey)
			if hexKey == "" {
				return fmt.Errorf("no key given: pipe the hex key on standard input or pass --key-file")
			}

			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			keys, err := keyring.New(cfg.KeyringBackend, cfg.DataDir)
			if err != nil {
				return err
			}
			privBytes, err := hex.DecodeString(hexKey)
			if err != nil {
				return fmt.Errorf("invalid hex key: %w", err)
			}
			info, err := keys.Import(args[0], keyring.KeyType(keyType), privBytes)
			if err != nil {
				return fmt.Errorf("importing key: %w", err)
			}
			fmt.Printf("Imported key: %s (%s)\n", info.Name, info.Address)
			return nil
		},
	}
	cmd.Flags().StringVar(&keyType, "type", "dilithium5", "key type (currently supported: dilithium5)")
	cmd.Flags().StringVar(&keyFile, "key-file", "", "read the hex private key from this file instead of standard input")
	cmd.Flags().BoolVar(&unsafeArgv, "unsafe-argv", false, "accept the key as a second argument (visible in the process list and shell history)")
	return cmd
}

func keysExportCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "export <name>",
		Short: "Export a private key in hex",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			keys, err := keyring.New(cfg.KeyringBackend, cfg.DataDir)
			if err != nil {
				return err
			}
			privBytes, err := keys.Export(args[0])
			if err != nil {
				return fmt.Errorf("exporting key: %w", err)
			}
			if out == "" {
				fmt.Println(hex.EncodeToString(privBytes))
				return nil
			}
			// --out writes the file qorechaind's `tx pqc cosign --pqc-key` reads:
			// bare hex, no trailing newline (qorechaind rejects one with
			// "encoding/hex: invalid byte: U+000A"), readable by the owner only.
			// Redirecting the stdout form produced exactly that broken file, and
			// register used to tell operators to do it.
			if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
				return err
			}
			return os.WriteFile(out, []byte(hex.EncodeToString(privBytes)), 0o600)
		},
	}
	cmd.Flags().StringVar(&out, "out", "", "write the key to this file in the format qorechaind --pqc-key reads (mode 0600)")
	return cmd
}

// registerCmd registers this node on chain.
//
// With the operator key in the keyring (`keys add-operator`) it signs and sends
// every step itself: the node's Dilithium-5 key attached as the account's
// post-quantum key, the missing stake when --delegate-to names a validator,
// then the registration. Without it, or with --print, it prints the same steps
// as qorechaind commands, the only path before v3.1.8.
func registerCmd() *cobra.Command {
	var nodeType, ver, delegateTo string
	var printOnly bool
	cmd := &cobra.Command{
		Use:          "register",
		Short:        "Register this node on chain (post-quantum key, stake, registration)",
		SilenceUsage: true, // the refusal is the answer; usage text buries it
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			keys, err := keyring.New(cfg.KeyringBackend, cfg.DataDir)
			if err != nil {
				return err
			}
			info, err := keys.Get(cfg.KeyName)
			if err != nil {
				return fmt.Errorf("node key %q not found: %w", cfg.KeyName, err)
			}
			if cfg.OperatorAddress == "" {
				return fmt.Errorf("operator_address is not set.\n\n%s\n\nRun: %s keys add-operator --recover", noAddressNote, Binary)
			}
			if err := config.ValidateOperatorAddress(cfg.OperatorAddress); err != nil {
				return err
			}

			// The chain refuses a registration without an active licence, so ask
			// it first and say plainly where the licence comes from, instead of
			// printing commands the chain will reject.
			ctx := context.Background()
			lcd := cfg.APIAddr
			if lcd == "" {
				lcd = client.DeriveLCDURL(cfg.RPCAddr)
			}
			chain := client.New(cfg.RPCAddr, lcd)
			lic, err := chain.LicenseCheck(ctx, cfg.OperatorAddress, client.FeatureLightNodeOperator)
			if err != nil {
				return fmt.Errorf("checking the licence on %s: %w", cfg.RPCAddr, err)
			}
			if blocked, msg := daemon.LicenceGate(cfg.ChainID, cfg.OperatorAddress, lic); blocked {
				return errors.New(msg)
			}
			if registered, node, err := chain.LightNodeRegistration(ctx, cfg.OperatorAddress); err != nil {
				return fmt.Errorf("checking the registration on %s: %w", cfg.RPCAddr, err)
			} else if registered {
				fmt.Printf("Already registered: %s is a %s node, status %s.\n",
					cfg.OperatorAddress, node.LightNode.NodeType, registrationLine(node.LightNode, lightNodeParams(ctx, chain)))
				return nil
			}

			// The chain refuses a registration below min_delegated_stake (code 13,
			// "insufficient delegated stake"), after the operator has paid the fee
			// for a transaction that cannot pass. Say so first.
			stakeShort := ""
			have, need := new(big.Int), new(big.Int)
			stakeKnown := false
			if params, err := chain.LightNodeParams(ctx); err == nil {
				if _, ok := need.SetString(params.MinDelegatedStake, 10); ok {
					// The chain counts only stake bonded to BONDED validators
					// (staking GetDelegatorBonded). A delegation to a jailed or
					// unbonded validator passed this check and was then refused
					// on chain, so it is left out here too.
					dels, derr := chain.Delegations(ctx, cfg.OperatorAddress)
					vals, verr := chain.Validators(ctx)
					if derr == nil && verr == nil {
						stakeKnown = true
						have.Set(client.BondedStake(dels, vals))
						if have.Cmp(need) < 0 {
							stakeShort = fmt.Sprintf("%s uqor delegated, %s required", have, need)
						}
					}
				}
			}

			if len(info.PubKey) == 0 {
				return fmt.Errorf("node key %q has no public key; re-create it with: "+Binary+" keys create <name>", info.Name)
			}

			// Native signing: this binary sends the transactions itself, on any
			// platform. The printed qorechaind commands remain for operators
			// whose account key lives in a qorechaind keyring.
			if !printOnly {
				native, why := daemon.NativeSigner(cfg, keys, lcd)
				if native != nil {
					return registerNative(ctx, native, info.PubKey, nodeType, ver, have, need, stakeKnown, delegateTo)
				}
				fmt.Printf("Not signing here: %s.\n", why)
				fmt.Printf("To let this node sign for itself, run `%s keys add-operator --recover` with the operator account's words.\n", Binary)
				fmt.Println("Otherwise, run these with qorechaind:")
				fmt.Println()
			}
			pub := hex.EncodeToString(info.PubKey)
			// Every printed command names the node explicitly. qorechaind's
			// default is a full node on localhost, which an operator running
			// a light node usually does not have.
			node := "--node " + daemon.QorechaindNode(cfg.RPCAddr)
			fmt.Printf("Licence:          active (lightnode_operator)\n")
			fmt.Printf("Operator address: %s\n", cfg.OperatorAddress)
			fmt.Printf("Node key:         %s (%s)\n", info.Name, info.Type)
			fmt.Printf("Node type:        %s\n", nodeType)
			fmt.Printf("Version:          %s\n", ver)
			fmt.Println()
			fmt.Println("1. Once only: attach this node key to the operator account as its post-quantum key.")
			fmt.Println("   Skip if the account already has one (check: curl -s " + strings.TrimRight(lcd, "/") + "/qorechain/pqc/v1/account/" + cfg.OperatorAddress + ").")
			fmt.Println("   If it has a DIFFERENT key (for example one registered from a wallet), use a dedicated operator account instead.")
			fmt.Println("   Export the key into qorechaind's key directory and register it:")
			fmt.Printf("     "+Binary+" keys export %s --out ~/.qorechaind/pqc/%s.dilithium\n", info.Name, info.Name)
			fmt.Printf("     qorechaind tx pqc register-key-v2 dilithium5 %s hybrid --from operator --chain-id %s %s --gas 400000 --fees 40000uqor -y\n", pub, cfg.ChainID, node)
			fmt.Println()
			step := 2
			if stakeShort != "" {
				fmt.Printf("%d. Delegate stake first: the chain refuses a registration below its minimum (%s).\n", step, stakeShort)
				fmt.Printf("     qorechaind tx staking delegate <qorvaloper...> <amount>uqor --from operator --chain-id %s %s --gas 400000 --fees 40000uqor --generate-only > delegate.json\n", cfg.ChainID, node)
				fmt.Printf("     qorechaind tx pqc cosign delegate.json --from operator --pqc-key %s --chain-id %s %s\n", info.Name, cfg.ChainID, node)
				fmt.Println()
				step++
			}
			fmt.Printf("%d. Register the node (generate, then cosign with the post-quantum key):\n", step)
			fmt.Printf("     qorechaind tx lightnode register %s %s --from operator --chain-id %s %s --gas 300000 --fees 30000uqor --generate-only > register.json\n", nodeType, ver, cfg.ChainID, node)
			fmt.Printf("     qorechaind tx pqc cosign register.json --from operator --pqc-key %s --chain-id %s %s\n", info.Name, cfg.ChainID, node)
			fmt.Println()
			fmt.Println("\"operator\" is the qorechaind key name holding " + cfg.OperatorAddress + "; adjust if yours differs.")
			fmt.Println("Once the registration is in a block, `" + Binary + " start` heartbeats on its own through qorechaind. Rewards begin with the first heartbeat.")
			return nil
		},
	}
	cmd.Flags().StringVar(&nodeType, "type", NodeType, "node type: sx or ux")
	cmd.Flags().StringVar(&ver, "version", Version, "node version")
	cmd.Flags().BoolVar(&printOnly, "print", false, "print qorechaind commands instead of signing")
	cmd.Flags().StringVar(&delegateTo, "delegate-to", "", "qorvaloper... to delegate the missing stake to, if the account is below the minimum")
	return cmd
}

// registerNative attaches the post-quantum key if the account has none,
// delegates the missing stake when asked to, and registers the node, each
// step confirmed in a block before the next.
func registerNative(ctx context.Context, s *chaintx.Signer, nodePub []byte, nodeType, ver string,
	have, need *big.Int, stakeKnown bool, delegateTo string) error {
	op := s.Address()
	done := func(what string, r chaintx.Result) {
		fmt.Printf("  %-22s in block %d (%s)\n", what, r.Height, r.TxHash)
	}
	fmt.Printf("Operator %s, licence active. Signing here.\n\n", op)

	exists, err := s.AccountExists(ctx)
	if err != nil {
		return fmt.Errorf("reading the operator account: %w", err)
	}
	if !exists {
		return chaintx.ErrNoAccount
	}

	registered, found, err := s.RegisteredPQCKey(ctx)
	if err != nil {
		return fmt.Errorf("reading the account's post-quantum key: %w", err)
	}
	switch {
	case found && !bytes.Equal(registered, nodePub):
		return fmt.Errorf("the operator account already has a different post-quantum key (registered elsewhere, "+
			"for example from a wallet), so it is not registered again. If that key came from this account's words, "+
			"run `%s keys rotate-pqc` and enter them: the node then signs with it (moved to the canonical key if needed). "+
			"If a wallet keeps its own key, use a dedicated operator account", Binary)
	case found:
		fmt.Println("  post-quantum key       already registered")
	default:
		if pqc.HasWeakKeyStructure(nodePub) {
			return errors.New(pqc.WeakKeyMessage)
		}
		pop, err := s.SupportsProofOfPossession(ctx)
		if err != nil {
			return err
		}
		msg, err := chaintx.MsgRegisterPQCKeyV2(s.ChainID, op, s.PQCPub, s.PQCPriv, pop)
		if err != nil {
			return err
		}
		// Simulated first: a refused key (proof, structure, reuse) costs no fee.
		s.SimulateFirst = true
		r, err := s.SubmitClassical(ctx, 400000, msg)
		s.SimulateFirst = false
		if err != nil {
			// Registered meanwhile (another run, a wallet): the same key is
			// success, a different one is the mismatch above.
			if now, ok, qerr := s.RegisteredPQCKey(ctx); qerr == nil && ok {
				if bytes.Equal(now, nodePub) {
					fmt.Println("  post-quantum key       already registered")
					break
				}
				return fmt.Errorf("the operator account got a different post-quantum key meanwhile. Run `%s keys rotate-pqc` "+
					"if it came from this account's words, or use a dedicated operator account", Binary)
			}
			return fmt.Errorf("registering the post-quantum key: %w", keyErrorHint(err))
		}
		done("post-quantum key", r)
	}

	if stakeKnown && have.Cmp(need) < 0 {
		short := new(big.Int).Sub(need, have)
		if delegateTo == "" {
			return fmt.Errorf("the account has %s uqor delegated and the chain requires %s. "+
				"Run again with --delegate-to <qorvaloper...> to delegate the missing %s uqor "+
				"(any bonded validator counts)", have, need, short)
		}
		r, err := s.Submit(ctx, 400000, chaintx.MsgDelegate(op, delegateTo, chaintx.Coin{Denom: "uqor", Amount: short.String()}))
		if err != nil {
			return fmt.Errorf("delegating: %w", err)
		}
		done("delegated "+short.String()+" uqor", r)
	}

	r, err := s.Submit(ctx, 300000, chaintx.MsgRegisterLightNode(op, nodeType, ver))
	if err != nil {
		return fmt.Errorf("registering the node: %w", err)
	}
	done("light node registered", r)

	// Rewards begin with the first heartbeat, and the chain takes it right
	// after the registration. The node is registered whatever happens to it,
	// so a failure here is reported, not returned.
	s.SimulateFirst = true
	hb, err := s.Submit(ctx, firstHeartbeatGas, chaintx.MsgHeartbeat(op))
	s.SimulateFirst = false
	if err != nil {
		fmt.Printf("\n%s\n", firstHeartbeatNote(err))
		return nil
	}
	done("first heartbeat", hb)
	fmt.Printf("\nRewards begin with this heartbeat. Run `%s start` and keep it running: it sends the next ones on its own.\n", Binary)
	return nil
}

// firstHeartbeatGas is the gas limit of the heartbeat `register` sends. A
// heartbeat uses about 170,000; the simulation raises the limit if needed.
const firstHeartbeatGas = 200000

// firstHeartbeatNote explains why `register` ends without a heartbeat. The
// node is registered either way.
func firstHeartbeatNote(err error) string {
	if chaintx.TooEarly(err) {
		return fmt.Sprintf("The node is registered. Its heartbeat is not due yet: the chain takes one only after the full interval "+
			"since this account's previous one. Run `%s start` and keep it running: it sends the heartbeat as soon as it is due, "+
			"and rewards begin with it.", Binary)
	}
	return fmt.Sprintf("The node is registered, but its first heartbeat did not go through: %v\n"+
		"Rewards begin with the first heartbeat. Run `%s start`: it sends one as soon as it is synced.", err, Binary)
}

// lightNodeParams reads the chain's light node params for registrationLine;
// without an answer the line leaves out what depends on them.
func lightNodeParams(ctx context.Context, chain *client.Client) client.LightNodeParamsResponse {
	if p, err := chain.LightNodeParams(ctx); err == nil && p != nil {
		return *p
	}
	return client.LightNodeParamsResponse{}
}

// registrationLine describes a registered node: whether it has sent a
// heartbeat in this registration, without which it earns nothing, and the
// uptime its rewards are judged on, when the chain reports it. The chain
// reports height 0 for a node that never sent one.
func registrationLine(n client.LightNodeView, p client.LightNodeParamsResponse) string {
	if n.LastHeartbeat == "" || n.LastHeartbeat == "0" {
		return fmt.Sprintf("%s, no heartbeat yet: rewards begin with the first heartbeat (run: %s start)", n.Status, Binary)
	}
	if n.HeartbeatCarried {
		from := ""
		last, e1 := strconv.ParseInt(n.LastHeartbeat, 10, 64)
		interval, e2 := strconv.ParseInt(p.HeartbeatInterval, 10, 64)
		if e1 == nil && e2 == nil && interval > 0 {
			from = fmt.Sprintf(", accepted from height %d", last+interval)
		}
		return fmt.Sprintf("%s, no heartbeat in this registration yet: rewards begin with the next one%s (run: %s start)", n.Status, from, Binary)
	}
	line := fmt.Sprintf("%s, last heartbeat at height %s", n.Status, n.LastHeartbeat)
	if up, ok := percent(n.Uptime); ok {
		line += ", uptime " + up
		if min, ok := percent(p.MinUptimeForRewards); ok {
			line += " (rewards need " + min + ")"
		}
	}
	return line
}

// percent writes one of the chain's ratios as a percentage, rounded down so
// that a value just under a limit never reads as the limit. Anything but a
// plain decimal from 0 to 1 is not a ratio.
func percent(ratio string) (string, bool) {
	if len(ratio) > 32 || strings.Trim(ratio, "0123456789.") != "" {
		return "", false
	}
	v, ok := new(big.Rat).SetString(ratio)
	if !ok || v.Cmp(big.NewRat(1, 1)) > 0 {
		return "", false
	}
	v.Mul(v, big.NewRat(1000, 1))
	tenths := new(big.Int).Quo(v.Num(), v.Denom()).Int64()
	if tenths%10 == 0 {
		return fmt.Sprintf("%d%%", tenths/10), true
	}
	return fmt.Sprintf("%d.%d%%", tenths/10, tenths%10), true
}

// validatorsCmd queries and displays bonded validators.
func validatorsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validators",
		Short: "List bonded validators",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			d, err := daemon.New(cfg)
			if err != nil {
				return err
			}
			defer d.Close()

			vals, err := d.Chain().Validators(context.Background())
			if err != nil {
				return fmt.Errorf("querying validators: %w", err)
			}

			if len(vals) == 0 {
				fmt.Println("No validators found.")
				return nil
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintf(w, "OPERATOR\tSTATUS\tTOKENS\tJAILED\n")
			for _, v := range vals {
				fmt.Fprintf(w, "%s\t%s\t%s\t%v\n", v.OperatorAddress, v.Status, v.Tokens, v.Jailed)
			}
			w.Flush()
			return nil
		},
	}
}

// delegationCmd shows current delegations from local DB.
func delegationCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delegation",
		Short: "Show current delegations",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			d, err := daemon.New(cfg)
			if err != nil {
				return err
			}
			defer d.Close()

			delegations, err := d.Delegations().GetDelegations(context.Background())
			if err != nil {
				return fmt.Errorf("querying delegations: %w", err)
			}

			if len(delegations) == 0 {
				fmt.Println("No delegations found. Run the daemon to sync delegation state.")
				return nil
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintf(w, "VALIDATOR\tAMOUNT (uqor)\tUPDATED\n")
			for _, del := range delegations {
				fmt.Fprintf(w, "%s\t%s\t%s\n", del.Validator, del.Amount, del.UpdatedAt)
			}
			w.Flush()
			return nil
		},
	}
}

// rewardsCmd shows pending rewards from chain.
func rewardsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rewards",
		Short: "Show pending staking rewards",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			d, err := daemon.New(cfg)
			if err != nil {
				return err
			}
			defer d.Close()

			total, err := d.Delegations().GetTotalRewards(context.Background())
			if err != nil {
				return fmt.Errorf("querying rewards: %w", err)
			}
			fmt.Printf("Pending Rewards: %s uqor\n", total)
			return nil
		},
	}
}

// networkCmd shows network telemetry from local DB.
func networkCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "network",
		Short: "Show network telemetry from local database",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			d, err := daemon.New(cfg)
			if err != nil {
				return err
			}
			defer d.Close()

			// Show recent synced headers as a quick network overview
			headers, err := d.LightClient().RecentHeaders(5)
			if err != nil {
				return fmt.Errorf("querying headers: %w", err)
			}

			fmt.Printf("Latest synced height: %d\n\n", d.LightClient().LatestHeight())
			if len(headers) > 0 {
				w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
				fmt.Fprintf(w, "HEIGHT\tTIME\tHASH\n")
				for _, h := range headers {
					hashDisplay := h.Hash
					if len(hashDisplay) > 16 {
						hashDisplay = hashDisplay[:16] + "..."
					}
					fmt.Fprintf(w, "%d\t%s\t%s\n", h.Height, h.Time.Format("2006-01-02 15:04:05"), hashDisplay)
				}
				w.Flush()
			} else {
				fmt.Println("No headers synced yet. Start the daemon to begin syncing.")
			}
			return nil
		},
	}
}

// keysAddOperatorCmd stores the operator account's secp256k1 key, so the node
// signs its own transactions instead of driving qorechaind.
func keysAddOperatorCmd() *cobra.Command {
	var recover bool
	cmd := &cobra.Command{
		Use:   "add-operator",
		Short: "Store the operator account key so this node can sign (new, or --recover from its words)",
		Long: `Stores the operator account's key in this node's keyring.

Without --recover a new account is created and its 24 words are shown once:
write them down, they are the only backup. Send it QOR, then buy the licence
for its address.

With --recover the words of an existing account are read from standard input,
for example the account a licence was already bought for. The words are
derived exactly as qorechaind and Keplr derive them (m/44'/118'/0'/0/0).`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			keys, err := keyring.New(cfg.KeyringBackend, cfg.DataDir)
			if err != nil {
				return err
			}
			if _, err := keys.Get(daemon.OperatorKeyName); err == nil {
				return fmt.Errorf("the keyring already holds an operator key; remove it first if you mean to replace it")
			}

			var key chaintx.OperatorKey
			var words, line string
			if recover {
				fmt.Fprintln(cmd.ErrOrStderr(), "Enter the operator account's words, then Enter:")
				line, err = bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if err != nil && line == "" {
					return fmt.Errorf("reading the words: %w", err)
				}
				if key, err = chaintx.OperatorKeyFromMnemonic(line); err != nil {
					return err
				}
			} else {
				if key, words, err = chaintx.NewOperatorKey(); err != nil {
					return err
				}
			}

			addr := key.Address()
			if cfg.OperatorAddress != "" && cfg.OperatorAddress != addr {
				return fmt.Errorf("these words are account %s, but operator_address is %s. "+
					"The node can only sign for the account in operator_address", addr, cfg.OperatorAddress)
			}
			if recover {
				words = line
			}

			// The post-quantum key. An account set up in a wallet usually
			// already has one, derived from the same words; the chain accepts
			// only that key from then on, so the node must sign with it.
			pqcKey, note, err := choosePQCKey(cmd.Context(), cfg, keys, key, words, recover)
			if err != nil {
				return err
			}

			if _, err := keys.Import(daemon.OperatorKeyName, keyring.KeyTypeSecp256k1, key.Bytes()); err != nil {
				return fmt.Errorf("storing the key: %w", err)
			}
			if pqcKey != nil {
				if _, err := keys.Import(operatorPQCKeyName, keyring.KeyTypeDilithium5, pqcKey.Priv); err != nil {
					return fmt.Errorf("storing the post-quantum key: %w", err)
				}
				cfg.KeyName = operatorPQCKeyName
			}
			cfg.OperatorAddress = addr
			if err := config.Save(CfgFile, cfg); err != nil {
				return fmt.Errorf("keys stored, but writing %s failed: %w", CfgFile, err)
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Operator account: %s (operator_address in %s)\n", addr, CfgFile)
			fmt.Fprintf(out, "Post-quantum key: %s\n", note)
			if !recover {
				fmt.Fprintf(out, "\nWrite these 24 words down. They are shown once and are the only backup of this account:\n\n  %s\n\n", words)
				fmt.Fprintf(out, "Next: send this address some QOR for fees and the 1,000 QOR stake. Licence: %s.\n", daemon.LicenceSource(cfg.ChainID))
			}
			fmt.Fprintf(out, "Then run `%s register`.\n", Binary)
			return nil
		},
	}
	cmd.Flags().BoolVar(&recover, "recover", false, "read an existing account's words from standard input")
	return cmd
}

// operatorPQCKeyName is the keyring entry for a post-quantum key derived from
// the operator account's words.
const operatorPQCKeyName = "operator-pqc"

// choosePQCKey picks the post-quantum key the node signs with:
//
//   - the account already has one: use it if it is this node's current key or
//     one derived from the words (wallet-adapter or dashboard derivation);
//     anything else cannot be reproduced here, and the node could not sign;
//   - it has none: a key derived from the words, so the account's words
//     restore the node's key too.
//
// A nil key means "keep the node key onboard created" (it is the registered one).
func choosePQCKey(ctx context.Context, cfg config.Config, keys keyring.Backend, op chaintx.OperatorKey,
	words string, existing bool) (*chaintx.PQCKey, string, error) {
	derived, err := chaintx.PQCKeysFromMnemonic(op.Address(), words)
	if err != nil {
		return nil, "", err
	}
	if !existing {
		return &derived[0], "derived from these words (registered by `register`)", nil
	}

	lcd := cfg.APIAddr
	if lcd == "" {
		lcd = client.DeriveLCDURL(cfg.RPCAddr)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	registered, found, err := chaintx.NewSigner(lcd, cfg.ChainID, op, nil, nil).RegisteredPQCKey(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("reading whether %s already has a post-quantum key: %w", op.Address(), err)
	}
	if !found {
		return &derived[0], "derived from these words (registered by `register`)", nil
	}
	if info, err := keys.Get(cfg.KeyName); err == nil && bytes.Equal(info.PubKey, registered) {
		return nil, "this node's key " + cfg.KeyName + ", already registered on the account", nil
	}
	old := matchRegistered(derived, registered)
	switch {
	case old == nil:
	case old.Canonical() || old.Derivation == chaintx.DerivationLegacy:
		// The legacy key signs as well as any: it is kept, and `keys
		// rotate-pqc` moves it to the canonical one when the operator wants.
		return old, "the one already registered on the account, derived from these words (" + old.Derivation + ")", nil
	default:
		// Registered from the words exactly as typed (case, spacing): rotate
		// to the canonical key, so every wallet and SDK derives the same one.
		r, err := rotateToCanonical(ctx, lcd, cfg.ChainID, op, *old, derived[0])
		if err != nil {
			return old, fmt.Sprintf("the one already registered on the account, derived from the words as typed (%s). "+
				"Rotating it to the canonical key failed (%v); the node signs with it meanwhile. "+
				"Run `%s keys rotate-pqc` once the account has QOR for the fee", old.Derivation, err, Binary), nil
		}
		return &derived[0], fmt.Sprintf("the canonical key derived from these words; the account's key from the words as typed "+
			"was rotated to it in block %d (%s)", r.Height, r.TxHash), nil
	}
	return nil, "", errors.New("the account already has a post-quantum key that is not derived from these words " +
		"(a wallet that generates and keeps its own key). This node cannot sign for it. Use a dedicated operator account")
}
