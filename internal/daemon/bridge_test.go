package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wickford/slackarr/internal/slackx"
)

func TestRotatingLogRotatesAtCap(t *testing.T) {
	p := filepath.Join(t.TempDir(), "daemon.log")
	rl, err := openRotatingLog(p, 64)
	if err != nil {
		t.Fatalf("openRotatingLog: %v", err)
	}
	defer rl.Close()

	chunk := strings.Repeat("a", 40) + "\n"
	if _, err := rl.Write([]byte(chunk)); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if _, err := rl.Write([]byte(chunk)); err != nil {
		t.Fatalf("second write (triggers rotation): %v", err)
	}

	cur, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read active log: %v", err)
	}
	prev, err := os.ReadFile(p + ".1")
	if err != nil {
		t.Fatalf("read rotated log: %v", err)
	}
	if string(cur) != chunk || string(prev) != chunk {
		t.Fatalf("unexpected rotation contents: cur=%q prev=%q", string(cur), string(prev))
	}
}

func TestBridgeAndStatusSignature(t *testing.T) {
	b := NewBridge()
	if b.Running() {
		t.Fatal("fresh bridge must not report running")
	}
	sessions := newSessionSet()
	sessions.put("T1", &runtime{sess: slackx.NewSession("Acme", "T1", "U1", "xoxc", "xoxd")})
	kicked := 0
	b.attach(sessions, func() { kicked++ })
	if !b.Running() {
		t.Fatal("attached bridge must report running")
	}
	st, err := b.Status()
	if err != nil || !st.Running || len(st.Workspaces) != 1 || st.Workspaces[0].TeamID != "T1" {
		t.Fatalf("unexpected bridge status: %+v err=%v", st, err)
	}
	if err := b.Reload(); err != nil || kicked != 1 {
		t.Fatalf("Reload = %v, kicked = %d", err, kicked)
	}
	sig1 := statusSignature(st)
	sig2 := statusSignature(st)
	if sig1 != sig2 {
		t.Fatalf("signature not deterministic: %q vs %q", sig1, sig2)
	}
	b.detach()
	if b.Running() {
		t.Fatal("detached bridge must not report running")
	}
}
