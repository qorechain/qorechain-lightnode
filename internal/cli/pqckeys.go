package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qorechain/qorechain-lightnode/internal/chaintx"
	"github.com/qorechain/qorechain-lightnode/internal/client"
	"github.com/qorechain/qorechain-lightnode/internal/config"
	"github.com/qorechain/qorechain-lightnode/internal/keyring"
	"github.com/qorechain/qorechain-lightnode/internal/pqc"
)

// keyErrorHint turns the chain's refusals of a post-quantum key message into
// what the operator should do, and says whether a fee was spent: a refusal at
// simulation or at the mempool costs nothing, a failure inside a block is
// charged its fee. Key messages are simulated first, so the block case is
// rare, but the text never claims a fee was not spent when it was.
func keyErrorHint(err error) error {
	if err == nil {
		return nil
	}
	s := err.Error()
	fee := "Nothing was included in a block and no fee was spent."
	if strings.Contains(s, "failed in the block") {
		fee = "The transaction was included in a block, so its fee was charged."
	}
	// The module's code decides where the chain gives one, the words otherwise.
	is := func(code uint32, words string) bool {
		if cs, c, ok := chaintx.ChainCode(err); ok {
			return cs == "pqc" && c == code
		}
		return strings.Contains(s, words) || strings.Contains(s, fmt.Sprintf("code %d", code))
	}
	switch {
	case is(231, "proof of possession"):
		return fmt.Errorf("%w\n\nThe chain could not check that this node holds the key (proof of possession). %s "+
			"Update to the latest %s and run `%s register` again; if it still fails, create a fresh node key with `%s keys create`",
			err, fee, Binary, Binary, Binary)
	case is(230, "no post-quantum protection"):
		return fmt.Errorf("%w\n\nThe chain refuses this post-quantum key. %s Create a new node key with `%s keys create`", err, fee, Binary)
	case is(417, "already registered for another account"):
		return fmt.Errorf("%w\n\nThis post-quantum key is already used by another account, and a key can belong to only one. %s "+
			"Generate a new node key with `%s keys create <name>`, set key_name to it, and run `%s register` again", err, fee, Binary, Binary)
	case is(232, "used by this account before"):
		return fmt.Errorf("%w\n\nThe account used this key before and the chain does not take it back. %s Create a new node key with `%s keys create`", err, fee, Binary)
	}
	return err
}

// rotateToCanonical moves the account from old, its registered key, to the
// canonical key derived from its words. It simulates first, so a refusal
// costs nothing.
func rotateToCanonical(ctx context.Context, lcd, chainID string, op chaintx.OperatorKey, old, canonical chaintx.PQCKey) (chaintx.Result, error) {
	if pqc.HasWeakKeyStructure(canonical.Pub) {
		return chaintx.Result{}, errors.New(pqc.WeakKeyMessage)
	}
	msg, err := chaintx.MsgRotatePQCKeyTo(chainID, op.Address(), old, canonical)
	if err != nil {
		return chaintx.Result{}, err
	}
	s := chaintx.NewSigner(lcd, chainID, op, old.Pub, old.Priv)
	s.SimulateFirst = true
	r, err := s.Submit(ctx, 400000, msg)
	if err != nil {
		return r, keyErrorHint(err)
	}
	return r, nil
}

// matchRegistered finds, among the keys derived from the words, the one the
// account registered.
func matchRegistered(derived []chaintx.PQCKey, registered []byte) *chaintx.PQCKey {
	for i := range derived {
		if bytes.Equal(derived[i].Pub, registered) {
			return &derived[i]
		}
	}
	return nil
}

// keysRotatePQCCmd moves an account whose post-quantum key came from an older
// derivation of its words (the words as typed, or the dashboard's older form)
// to the canonical key, and makes that the key this node signs with.
func keysRotatePQCCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rotate-pqc",
		Short: "Rotate the operator account's post-quantum key to the canonical one derived from its words",
		Long: `Reads the operator account's words from standard input, finds which
derivation of them produced the key registered on the account, and, unless it
is already the canonical one, rotates the account to the canonical key. The
rotation is simulated first, so a refusal costs no fee. The node then signs
with the canonical key.`,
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
			fmt.Fprintln(cmd.ErrOrStderr(), "Enter the operator account's words, then Enter:")
			line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			if err != nil && line == "" {
				return fmt.Errorf("reading the words: %w", err)
			}
			op, err := chaintx.OperatorKeyFromMnemonic(line)
			if err != nil {
				return err
			}
			if cfg.OperatorAddress != "" && cfg.OperatorAddress != op.Address() {
				return fmt.Errorf("these words are account %s, but operator_address is %s", op.Address(), cfg.OperatorAddress)
			}
			lcd := cfg.APIAddr
			if lcd == "" {
				lcd = client.DeriveLCDURL(cfg.RPCAddr)
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			registered, found, err := chaintx.NewSigner(lcd, cfg.ChainID, op, nil, nil).RegisteredPQCKey(ctx)
			if err != nil {
				return fmt.Errorf("reading the account's post-quantum key: %w", err)
			}
			if !found {
				return fmt.Errorf("%s has no post-quantum key yet: run `%s register`, which registers the canonical one", op.Address(), Binary)
			}
			derived, err := chaintx.PQCKeysFromMnemonic(op.Address(), line)
			if err != nil {
				return err
			}
			old := matchRegistered(derived, registered)
			if old == nil {
				return errors.New("the account's post-quantum key is not derived from these words (a wallet that keeps its own key). " +
					"Rotate it from that wallet, or use a dedicated operator account")
			}
			out := cmd.OutOrStdout()
			target := derived[0]
			if !old.Canonical() {
				r, err := rotateToCanonical(ctx, lcd, cfg.ChainID, op, *old, target)
				if err != nil {
					return fmt.Errorf("rotating from the %s key: %w", old.Derivation, err)
				}
				fmt.Fprintf(out, "Rotated the post-quantum key from the %s derivation to the canonical one in block %d (%s).\n", old.Derivation, r.Height, r.TxHash)
			} else {
				fmt.Fprintln(out, "The registered key is already the canonical one.")
			}
			return useOperatorPQCKey(keys, &cfg, target, out)
		},
	}
}

// useOperatorPQCKey stores key as the node's operator-pqc keyring entry
// (replacing an older one) and points key_name at it.
func useOperatorPQCKey(keys keyring.Backend, cfg *config.Config, key chaintx.PQCKey, out interface{ Write([]byte) (int, error) }) error {
	if info, err := keys.Get(operatorPQCKeyName); err == nil {
		if bytes.Equal(info.PubKey, key.Pub) && cfg.KeyName == operatorPQCKeyName {
			fmt.Fprintf(out, "This node already signs with it (%s).\n", operatorPQCKeyName)
			return nil
		}
		if err := keys.Delete(operatorPQCKeyName); err != nil {
			return fmt.Errorf("replacing %s: %w", operatorPQCKeyName, err)
		}
	}
	if _, err := keys.Import(operatorPQCKeyName, keyring.KeyTypeDilithium5, key.Priv); err != nil {
		return fmt.Errorf("storing the post-quantum key: %w", err)
	}
	cfg.KeyName = operatorPQCKeyName
	if err := config.Save(CfgFile, *cfg); err != nil {
		return fmt.Errorf("key stored, but writing %s failed: %w", CfgFile, err)
	}
	fmt.Fprintf(out, "This node now signs with it (%s). Restart `%s start` if it is running.\n", operatorPQCKeyName, Binary)
	return nil
}
