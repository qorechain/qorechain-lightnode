package lightclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/qorechain/qorechain-lightnode/internal/client"
)

// rpcServer answers /status with tip and /block?height=N with a block whose
// hash depends only on N, for every N up to maxBlock; above it, or when down,
// it fails.
func rpcServer(t *testing.T, tip, maxBlock int64, down bool) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		switch {
		case r.URL.Path == "/status":
			fmt.Fprintf(w, `{"result":{"sync_info":{"latest_block_height":"%d"}}}`, tip)
		case r.URL.Path == "/block":
			h, _ := strconv.ParseInt(r.URL.Query().Get("height"), 10, 64)
			if h > maxBlock {
				http.Error(w, "height not available", http.StatusInternalServerError)
				return
			}
			fmt.Fprintf(w, `{"result":{"block_id":{"hash":"H%d"},"block":{"header":{"height":"%d","time":"2026-12-01T00:00:00Z"}}}}`, h, h)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func checker(t *testing.T, primary *httptest.Server, witnesses ...*httptest.Server) *crossChecker {
	var urls []string
	for _, w := range witnesses {
		urls = append(urls, w.URL)
	}
	cc, err := newCrossChecker(client.New(primary.URL, primary.URL), urls)
	if err != nil {
		t.Fatal(err)
	}
	return cc
}

// A primary that serves a block at a height no witness can serve must not
// get it stored as trusted when every witness errors.
func TestHeaderAtFailsClosedWhenEveryWitnessErrors(t *testing.T) {
	primary := rpcServer(t, 1_000_000_000, 1_000_000_000, false)
	w1 := rpcServer(t, 500, 500, false)
	w2 := rpcServer(t, 0, 0, true)
	cc := checker(t, primary, w1, w2)

	if _, err := cc.headerAt(context.Background(), 999_999_999); !errors.Is(err, errNoWitnessAnswered) {
		t.Fatalf("header from the primary alone was accepted: err=%v", err)
	}
	// A height a witness can serve is still corroborated.
	got, err := cc.headerAt(context.Background(), 499)
	if err != nil || got.Assurance != AssuranceCorroborated {
		t.Fatalf("corroborated height refused: %+v %v", got, err)
	}
}

// The primary alone cannot set a future tip: the tip is the lowest one
// reported by the answering sources.
func TestTipIsTheLowestAnsweringSource(t *testing.T) {
	primary := rpcServer(t, 1_000_000_000, 1_000_000_000, false)
	w1 := rpcServer(t, 500, 500, false)
	w2 := rpcServer(t, 0, 0, true)
	cc := checker(t, primary, w1, w2)

	tip, err := cc.tip(context.Background())
	if err != nil || tip != 500 {
		t.Fatalf("tip = %d (%v), want 500 from the witness", tip, err)
	}

	allDown := checker(t, primary, w2)
	if _, err := allDown.tip(context.Background()); !errors.Is(err, errNoWitnessAnswered) {
		t.Fatalf("every witness down, but the primary's tip was taken: %v", err)
	}
}

// Without witnesses the node runs single-source, as before, and says so.
func TestNoWitnessesStillFollowsThePrimary(t *testing.T) {
	primary := rpcServer(t, 800, 800, false)
	cc := checker(t, primary)
	tip, err := cc.tip(context.Background())
	if err != nil || tip != 800 {
		t.Fatalf("tip = %d (%v), want 800", tip, err)
	}
	got, err := cc.headerAt(context.Background(), 799)
	if err != nil || got.Assurance != AssuranceTrusted {
		t.Fatalf("single source: %+v %v", got, err)
	}
	if !strings.HasPrefix(got.Header.Hash, "H") {
		t.Fatalf("hash %q", got.Header.Hash)
	}
}
