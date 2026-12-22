package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestParseBridgeOptions(t *testing.T) {
	t.Setenv("WHATSAPP_PAIR_PHONE", "5511999990000")
	o, err := parseBridgeOptions(nil)
	if err != nil || o.pairPhone != "5511999990000" || o.logout {
		t.Fatalf("defaults = %+v, %v; want the phone from the environment", o, err)
	}
	o, err = parseBridgeOptions([]string{"-logout", "-pair-phone", "79990001122"})
	if err != nil || o.pairPhone != "79990001122" || !o.logout {
		t.Fatalf("flags = %+v, %v", o, err)
	}
	if _, err := parseBridgeOptions([]string{"-bogus"}); err == nil {
		t.Fatal("unknown flag accepted")
	}
}

type fakeLogout struct {
	paired, online bool
	connectErr     error
	calls          []string
}

func (f *fakeLogout) IsPaired() bool { return f.paired }
func (f *fakeLogout) Connect() error { f.calls = append(f.calls, "connect"); return f.connectErr }
func (f *fakeLogout) WaitForConnection(time.Duration) bool {
	f.calls = append(f.calls, "wait")
	return f.online
}
func (f *fakeLogout) Logout(context.Context) error { f.calls = append(f.calls, "logout"); return nil }

func TestLogoutBridge(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		c        fakeLogout
		unlinked bool
		err      error
		calls    int
	}{
		"not paired":    {},
		"unlinks":       {c: fakeLogout{paired: true, online: true}, unlinked: true, calls: 3},
		"offline":       {c: fakeLogout{paired: true}, err: errLogoutOffline, calls: 2},
		"connect fails": {c: fakeLogout{paired: true, connectErr: boom}, err: boom, calls: 1},
	} {
		t.Run(name, func(t *testing.T) {
			unlinked, err := logoutBridge(&tc.c)
			if unlinked != tc.unlinked || !errors.Is(err, tc.err) || len(tc.c.calls) != tc.calls {
				t.Fatalf("unlinked = %v, err = %v, calls = %v; want %v, %v, %d calls", unlinked, err, tc.c.calls, tc.unlinked, tc.err, tc.calls)
			}
		})
	}
}

func TestPairingPrompt(t *testing.T) {
	type step struct {
		code   string
		showQR bool
		err    bool
	}
	run := func(phone string, fail bool, events int) ([]step, int) {
		requests := 0
		p := pairingPrompt{phone: phone, request: func(string) (string, error) {
			requests++
			if fail {
				return "", errors.New("boom")
			}
			return "ABCD-EFGH", nil
		}}
		var got []step
		for range events {
			code, showQR, err := p.onQR()
			got = append(got, step{code, showQR, err != nil})
		}
		return got, requests
	}

	got, n := run("", false, 2)
	if n != 0 || got[0] != (step{showQR: true}) || got[1] != (step{showQR: true}) {
		t.Fatalf("without a phone: %+v, %d requests; want QR every time, no request", got, n)
	}
	got, n = run("79990001122", false, 3)
	if n != 1 || got[0] != (step{code: "ABCD-EFGH"}) || got[1] != (step{}) || got[2] != (step{}) {
		t.Fatalf("with a phone: %+v, %d requests; want the code once, then nothing", got, n)
	}
	got, n = run("79990001122", true, 2)
	if n != 1 || got[0] != (step{showQR: true, err: true}) || got[1] != (step{showQR: true}) {
		t.Fatalf("failed request: %+v, %d requests; want the error once, then QR codes", got, n)
	}
}

// The terminal must not ask for a code while the panel is getting one: the newer request would
// silently kill the code the person is typing.
func TestTerminalCodeYieldsToPanel(t *testing.T) {
	fp := &fakePairer{}
	pr := newPairing()
	if code, err := pr.terminalCode(fp, "79990001122"); code != "ABCD-EFGH" || err != nil {
		t.Fatalf("idle panel: %q, %v", code, err)
	}
	if pr.busy {
		t.Fatal("still busy after the request")
	}
	for name, set := range map[string]func(){
		"request running": func() { pr.busy, pr.cur = true, nil },
		"code live":       func() { pr.busy, pr.cur = false, &codeRequest{code: "WXYZ-1234"} },
	} {
		set()
		if code, err := pr.terminalCode(fp, "79990001122"); code != "" || err != nil {
			t.Errorf("%s: %q, %v; want no code", name, code, err)
		}
	}
	if len(fp.phones) != 1 {
		t.Fatalf("PairPhone calls = %d, want 1", len(fp.phones))
	}
	pr.busy, pr.cur = false, &codeRequest{dead: true}
	if code, _ := pr.terminalCode(fp, "79990001122"); code == "" {
		t.Fatal("a dead panel code still blocks the terminal")
	}
}

// If the panel's request then fails, the terminal still gets its code in the same cycle.
func TestTerminalCodeRetriesAfterPanelFailure(t *testing.T) {
	fp := &fakePairer{}
	pr := newPairing()
	pr.busy = true
	p := pairingPrompt{phone: "79990001122", request: func(phone string) (string, error) { return pr.terminalCode(fp, phone) }}
	if code, showQR, err := p.onQR(); code != "" || showQR || err != nil {
		t.Fatalf("panel busy: %q, %v, %v; want nothing", code, showQR, err)
	}
	pr.busy, pr.cur = false, &codeRequest{failed: true}
	if code, _, err := p.onQR(); code != "ABCD-EFGH" || err != nil {
		t.Fatalf("panel failed: %q, %v; want the terminal code", code, err)
	}
	if code, showQR, _ := p.onQR(); code != "" || showQR || len(fp.phones) != 1 {
		t.Fatalf("after the code: %q, %v, %d requests; want one request in all", code, showQR, len(fp.phones))
	}
}
