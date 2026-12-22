package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const key = "vgk_test_0123456789abcdefghij"

func setup(t *testing.T, h http.HandlerFunc) (*Client, *[]time.Duration) {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	c, err := New(s.URL, key, "test")
	if err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	return c, &waits
}

func TestNewRefusesBadSettings(t *testing.T) {
	for _, c := range [][2]string{{"http://api.example.com", key}, {"not an address", key}, {DefaultURL, "wrong"}, {DefaultURL, ""}} {
		if _, err := New(c[0], c[1], "test"); err == nil {
			t.Errorf("%q with key of %d characters was accepted", c[0], len(c[1]))
		} else if c[1] != "" && strings.Contains(err.Error(), c[1]) {
			t.Error("the error shows the key")
		}
	}
}

func TestRetriesKeepOneIdempotencyKey(t *testing.T) {
	var keys []string
	c, waits := setup(t, func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		switch len(keys) {
		case 1:
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(429)
		case 2:
			w.WriteHeader(503)
		default:
			_, _ = io.WriteString(w, `{"state":"published","version":4}`)
		}
	})
	res, err := c.PublishPolicy(context.Background(), "lab", PublishInput{Text: "x", Mode: "watch"})
	if err != nil || res.Version != 4 {
		t.Fatal(res, err)
	}
	if len(keys) != 3 || keys[0] == "" || keys[0] != keys[1] || keys[1] != keys[2] {
		t.Fatalf("keys %v", keys)
	}
	if (*waits)[0] < 7*time.Second {
		t.Fatalf("Retry-After was not used: %v", *waits)
	}
}

func TestErrorsAreNotRetried(t *testing.T) {
	n := 0
	c, _ := setup(t, func(w http.ResponseWriter, _ *http.Request) {
		n++
		w.WriteHeader(404)
		_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No network with that name."}}`)
	})
	_, err := c.GetPolicy(context.Background(), "nope")
	if !IsNotFound(err) || n != 1 || !strings.Contains(err.Error(), "No network with that name.") {
		t.Fatal(n, err)
	}
}

func TestCheckReadsAFailedCheck(t *testing.T) {
	c, _ := setup(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(422)
		_, _ = io.WriteString(w, `{"ok":false,"errors":[{"line":3,"message":"No such tag."}]}`)
	})
	got, err := c.CheckPolicy(context.Background(), "lab", "x", "watch")
	if err != nil || *got.OK || got.Errors[0].Line != 3 {
		t.Fatal(got, err)
	}
}
