package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qorechain/qorechain-lightnode/internal/chaintx"
	qpqc "github.com/qorechain/qorechain-pqc/go"
)

// registerChain is a chain on which the account already has the node key. It
// records which messages were broadcast; heartbeats can be refused.
func registerChain(t *testing.T, pub []byte, refuseHeartbeat bool) (string, *[]string) {
	t.Helper()
	var sent []string
	kind := func(r *http.Request) string {
		var b struct {
			TxBytes string `json:"tx_bytes"`
		}
		json.NewDecoder(r.Body).Decode(&b) //nolint:errcheck
		raw, _ := base64.StdEncoding.DecodeString(b.TxBytes)
		for _, k := range []string{"MsgRegisterLightNode", "MsgHeartbeat"} {
			if strings.Contains(string(raw), k) {
				return k
			}
		}
		return "other"
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/qorechain/pqc/"):
			io.WriteString(w, `{"found":true,"account":{"public_key":"`+base64.StdEncoding.EncodeToString(pub)+`"}}`)
		case strings.HasPrefix(p, "/cosmos/upgrade/v1beta1/applied_plan/"):
			io.WriteString(w, `{"height":"1"}`)
		case strings.HasPrefix(p, "/cosmos/auth/v1beta1/accounts/"):
			io.WriteString(w, `{"account":{"account_number":"42","sequence":"7"}}`)
		case p == "/cosmos/tx/v1beta1/simulate":
			if kind(r) == "MsgHeartbeat" && refuseHeartbeat {
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `{"code":5,"message":"insufficient funds"}`)
				return
			}
			io.WriteString(w, `{"gas_info":{"gas_used":"150000"}}`)
		case p == "/cosmos/tx/v1beta1/txs" && r.Method == http.MethodPost:
			sent = append(sent, kind(r))
			io.WriteString(w, `{"tx_response":{"txhash":"AB","code":0}}`)
		case strings.HasPrefix(p, "/cosmos/tx/v1beta1/txs/"):
			io.WriteString(w, `{"tx_response":{"txhash":"AB","height":"9","code":0}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &sent
}

func registerOn(t *testing.T, refuseHeartbeat bool) ([]string, error) {
	t.Helper()
	pub, priv, err := qpqc.MLDSA87.Keygen()
	if err != nil {
		t.Fatal(err)
	}
	op, err := chaintx.OperatorKeyFromMnemonic(words)
	if err != nil {
		t.Fatal(err)
	}
	url, sent := registerChain(t, pub, refuseHeartbeat)
	s := chaintx.NewSigner(url, "qorechain-diana", op, pub, priv)
	s.Poll = 0
	err = registerNative(context.Background(), s, pub, "sx", "3.1.16", big.NewInt(1), big.NewInt(1), true, "")
	return *sent, err
}

// Rewards begin with the first heartbeat, so register sends it itself instead
// of leaving it to the next `start`.
func TestRegisterSendsTheFirstHeartbeat(t *testing.T) {
	sent, err := registerOn(t, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(sent, ",") != "MsgRegisterLightNode,MsgHeartbeat" {
		t.Fatalf("broadcast %v, want the registration and then one heartbeat", sent)
	}
}

// The registration is in a block by then: a refused heartbeat must not make
// register report a failure, and is not broadcast.
func TestARefusedFirstHeartbeatDoesNotFailTheRegistration(t *testing.T) {
	sent, err := registerOn(t, true)
	if err != nil {
		t.Fatalf("register failed over the heartbeat: %v", err)
	}
	if strings.Join(sent, ",") != "MsgRegisterLightNode" {
		t.Fatalf("broadcast %v, want only the registration", sent)
	}
}

func TestStatusSaysRewardsBeginWithTheFirstHeartbeat(t *testing.T) {
	for _, last := range []string{"", "0"} {
		if got := registrationLine("active", last); !strings.Contains(got, "no heartbeat yet") || !strings.Contains(got, "rewards begin with the first heartbeat") {
			t.Errorf("last_heartbeat %q: %s", last, got)
		}
	}
	if got := registrationLine("active", "11922902"); got != "active, last heartbeat at height 11922902" {
		t.Errorf("a node with heartbeats: %s", got)
	}
}

// A node registered again less than an interval after its last heartbeat may
// have to wait for the rest of it. That is not a failure.
func TestAnEarlyFirstHeartbeatIsExplained(t *testing.T) {
	got := firstHeartbeatNote(errors.New(`simulation refused, not broadcast: {"code":9,"message":"heartbeat submitted too early"}`))
	if !strings.Contains(got, "not due yet") || strings.Contains(got, "did not go through") || !strings.Contains(got, "start") {
		t.Errorf("too early: %s", got)
	}
	got = firstHeartbeatNote(errors.New("simulation refused, not broadcast: insufficient funds"))
	if !strings.Contains(got, "did not go through") || !strings.Contains(got, "insufficient funds") || !strings.Contains(got, "is registered") {
		t.Errorf("other failure: %s", got)
	}
}
