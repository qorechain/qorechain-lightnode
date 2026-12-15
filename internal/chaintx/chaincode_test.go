package chaintx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// What diana answered on 2026-12-16 to a heartbeat simulated before it was
// due: the outer code is always 2, the module's own code is in details. The
// message is padded so the details lie past where the error text is cut.
func refusalBody(codespace string, code int) string {
	return fmt.Sprintf(`{"code":2,"message":"failed to execute message; message index: 0: some refusal [%s] with gas used: '151503'",`+
		`"details":[{"@type":"/cosmos.base.abci.v1beta1.TxResponse","height":"0","txhash":"","codespace":%q,"code":%d,"data":""}]}`,
		strings.Repeat("x", 400), codespace, code)
}

func TestARefusedSimulationCarriesTheChainCode(t *testing.T) {
	body := refusalBody("lightnode", 9)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, body)
	}))
	defer srv.Close()
	s := simSigner(t, srv.URL)
	_, err := s.simulate(context.Background(), []byte("tx"))
	if cs, code, ok := ChainCode(err); !ok || cs != "lightnode" || code != 9 {
		t.Fatalf("got %q %d %v from %v", cs, code, ok, err)
	}
	if !strings.Contains(err.Error(), "simulation refused") {
		t.Errorf("error text changed: %v", err)
	}
	for _, b := range []string{"", "<html>502</html>", `{"code":2,"message":"x"}`, `{"code":2,"details":[]}`, `{"details":[{"code":9}]}`} {
		body = b
		_, err := s.simulate(context.Background(), []byte("tx"))
		if _, _, ok := ChainCode(err); ok || err == nil {
			t.Errorf("body %q: a chain code was made up, or no error (%v)", b, err)
		}
	}
	if _, _, ok := ChainCode(errors.New("too early")); ok {
		t.Error("a chain code from a plain error")
	}
}
