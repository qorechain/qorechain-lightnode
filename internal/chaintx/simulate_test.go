package chaintx

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	qpqc "github.com/qorechain/qorechain-pqc/go"
)

// simChain answers like fakeChain, with a simulate endpoint that refuses or
// accepts, and counts broadcasts.
func simChain(t *testing.T, refuse bool) (*httptest.Server, *int, *int) {
	var sims, broadcasts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/cosmos/upgrade/v1beta1/applied_plan/"):
			io.WriteString(w, `{"height":"1"}`)
		case strings.HasPrefix(r.URL.Path, "/cosmos/auth/v1beta1/accounts/"):
			io.WriteString(w, `{"account":{"account_number":"42","sequence":"7"}}`)
		case r.URL.Path == "/cosmos/tx/v1beta1/simulate":
			sims++
			if refuse {
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `{"code":2,"message":"heartbeat too early"}`)
				return
			}
			io.WriteString(w, `{"gas_info":{"gas_wanted":"0","gas_used":"150000"},"result":{}}`)
		case r.URL.Path == "/cosmos/tx/v1beta1/txs" && r.Method == http.MethodPost:
			broadcasts++
			io.WriteString(w, `{"tx_response":{"txhash":"AB","code":0}}`)
		case strings.HasPrefix(r.URL.Path, "/cosmos/tx/v1beta1/txs/"):
			io.WriteString(w, `{"tx_response":{"txhash":"AB","height":"9","code":0}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &sims, &broadcasts
}

func simSigner(t *testing.T, url string) *Signer {
	key, _ := OperatorKeyFromMnemonic(testMnemonic)
	pub, priv, err := qpqc.MLDSA87.Keygen()
	if err != nil {
		t.Fatal(err)
	}
	s := NewSigner(url, "qorechain-vladi", key, pub, priv)
	s.Poll = 0
	s.SimulateFirst = true
	return s
}

func TestRefusedSimulationIsNotBroadcast(t *testing.T) {
	srv, sims, broadcasts := simChain(t, true)
	s := simSigner(t, srv.URL)
	if _, err := s.Submit(context.Background(), 300000, MsgHeartbeat(s.Address())); err == nil {
		t.Fatal("a transaction the simulation refused was reported as submitted")
	}
	if *sims != 1 || *broadcasts != 0 {
		t.Fatalf("simulations %d, broadcasts %d; want 1 and 0", *sims, *broadcasts)
	}
}

func TestAcceptedSimulationIsBroadcast(t *testing.T) {
	srv, sims, broadcasts := simChain(t, false)
	s := simSigner(t, srv.URL)
	if _, err := s.Submit(context.Background(), 300000, MsgHeartbeat(s.Address())); err != nil {
		t.Fatal(err)
	}
	if *sims != 1 || *broadcasts != 1 {
		t.Fatalf("simulations %d, broadcasts %d; want 1 and 1", *sims, *broadcasts)
	}
}
