package collie

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

func TestSuperStateEvictsRenamedLocalRouteSoPromptResolvesRemote(t *testing.T) {
	const (
		sharedName = "shared-task"
		localProj  = "/local/proj"
		remoteProj = "/remote/proj"
		marker     = "renamed-local-evict-marker-4821"
	)

	local := newFakeHerdr(t)
	local.ws["local"] = "local-space"
	local.panes["local:p1"] = &fakePane{
		ws:     "local",
		name:   sharedName,
		kind:   "claude",
		cwd:    localProj,
		status: "idle",
		screen: workerIdleScreen("claude"),
		sim:    true,
	}

	remote := newFakeHerdr(t)
	remote.ws["remote"] = "remote-space"
	remote.panes["remote:p1"] = &fakePane{
		ws:     "remote",
		name:   "other-task",
		kind:   "claude",
		cwd:    remoteProj,
		status: "idle",
		screen: workerIdleScreen("claude"),
		sim:    true,
	}

	h, m := remoteNode(t, remote, http.NotFoundHandler(), true)
	h.local.conn.dial = local.dial

	// Full live list binds shared-task to local:p1 initially.
	if _, err := h.Agents(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := h.listedPaneOfName(sharedName); got != "local:p1" {
		t.Fatalf("initial route = %q, want local:p1", got)
	}

	// Rename local pane away and move shared-task onto remote pane, then populate
	// the remote watch snapshot so superState executes a mixed partialLive pass.
	local.mu.Lock()
	local.panes["local:p1"].name = "renamed-local"
	local.mu.Unlock()
	remote.mu.Lock()
	remote.panes["remote:p1"].name = sharedName
	remote.mu.Unlock()
	seedRemoteWatchCache(t, m)

	s := &Server{herdr: h, home: t.TempDir()}
	sp, err := newSuper(s, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.sup = sp

	_ = s.superState(t.Context())

	if got := h.listedPaneOfName(sharedName); got != "" {
		t.Fatalf("stale local h.names route survived mixed superState: %q", got)
	}
	if got := h.listedPaneAt(agentLocation{sharedName, "", localProj}); got != "" {
		t.Fatalf("stale local h.located route = %q, want empty", got)
	}
	if got := h.listedPaneAt(agentLocation{sharedName, m.ID, remoteProj}); got != "" {
		t.Fatalf("cached remote watch frame populated h.located = %q, want empty", got)
	}

	wantRemotePane := join("remote:p1", m.ID)
	if err := h.Prompt(t.Context(), sharedName, marker); err != nil {
		t.Fatalf("Prompt(%q) failed: %v", sharedName, err)
	}
	if got := h.listedPaneOfName(sharedName); got != wantRemotePane {
		t.Fatalf("route after live Prompt resolution = %q, want %q", got, wantRemotePane)
	}
	if got := remote.count("agent.prompt"); got != 1 {
		t.Fatalf("remote agent.prompt count = %d, want 1", got)
	}
	if got := local.count("agent.prompt"); got != 0 {
		t.Fatalf("local agent.prompt count = %d, want 0", got)
	}
}

func TestStreamDialerAbortsStalledHeaderWriteWithoutDeliveringHeader(t *testing.T) {
	t.Run("real yamux peer reads only SYN then stops; timeout aborts without delivering header", func(t *testing.T) {
		clientConn, peerConn := net.Pipe()
		t.Cleanup(func() {
			_ = peerConn.Close()
			_ = clientConn.Close()
		})
		sess, err := yamux.Client(clientConn, nodeTunnelConfig())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sess.Close() })

		synRead := make(chan struct{})
		resumeRead := make(chan struct{})
		restCh := make(chan []byte, 1)
		go func() {
			syn := make([]byte, 12)
			_, _ = io.ReadFull(peerConn, syn)
			close(synRead)
			<-resumeRead
			rest, _ := io.ReadAll(peerConn)
			restCh <- rest
		}()

		dial := streamDialer(func() (net.Conn, error) { return sess.Open() }, nodeStreamHerdr)
		ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
		defer cancel()

		start := time.Now()
		conn, err := dial(ctx)
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) || conn != nil {
			t.Fatalf("dial = (%v, %v), want (nil, context.DeadlineExceeded)", conn, err)
		}
		if elapsed > 600*time.Millisecond {
			t.Fatalf("dial exceeded timeout budget: elapsed=%v", elapsed)
		}
		<-synRead
		close(resumeRead)

		select {
		case rest := <-restCh:
			if bytes.Contains(rest, []byte(nodeStreamHerdr+"\n")) {
				t.Fatalf("peer received stream header after cancellation: %q", rest)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("peer read did not observe aborted session EOF")
		}
		if !sess.IsClosed() {
			t.Fatal("stalled yamux session was not closed on cancelled header write")
		}
	})

	t.Run("WithCancel without deadline aborts blocked header write without waiting for peer", func(t *testing.T) {
		c1, c2 := net.Pipe()
		t.Cleanup(func() {
			_ = c1.Close()
			_ = c2.Close()
		})
		tracked := &closeTrackConn{Conn: c1}
		opened := make(chan struct{})
		dial := streamDialer(func() (net.Conn, error) {
			close(opened)
			return tracked, nil
		}, nodeStreamHerdr)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := dial(ctx)
			done <- err
		}()
		<-opened
		time.Sleep(20 * time.Millisecond)
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("dial err = %v, want context.Canceled", err)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("dial did not return promptly after cancel")
		}

		deadline := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(deadline) && !tracked.closed.Load() {
			time.Sleep(5 * time.Millisecond)
		}
		if !tracked.closed.Load() {
			t.Fatal("blocked header write stream was not closed after cancel")
		}
		got, _ := io.ReadAll(c2)
		if len(got) != 0 {
			t.Fatalf("peer read %q after cancelled header write, want empty", got)
		}
	})

	t.Run("WithCancel during blocked open closes late stream without writing header", func(t *testing.T) {
		c1, c2 := net.Pipe()
		t.Cleanup(func() {
			_ = c1.Close()
			_ = c2.Close()
		})
		tracked := &closeTrackConn{Conn: c1}
		entered := make(chan struct{})
		release := make(chan struct{})
		dial := streamDialer(func() (net.Conn, error) {
			close(entered)
			<-release
			return tracked, nil
		}, nodeStreamHerdr)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := dial(ctx)
			done <- err
		}()
		<-entered
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("dial err = %v, want context.Canceled", err)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("dial did not return promptly after cancel")
		}
		close(release)

		deadline := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(deadline) && !tracked.closed.Load() {
			time.Sleep(5 * time.Millisecond)
		}
		if !tracked.closed.Load() {
			t.Fatal("late stream opened after cancel was not closed")
		}
		got, _ := io.ReadAll(c2)
		if len(got) != 0 {
			t.Fatalf("peer read %q from late stream, want empty", got)
		}
	})
}

func TestLiveTakenNamesNeverDropsSuccessfulReplyUnderLoad(t *testing.T) {
	remote := newFakeHerdr(t)
	remote.add("wH", "mine", "occupied", "claude", "/remote/proj")
	h, m := remoteNode(t, remote, http.NotFoundHandler(), true)

	s := &Server{herdr: h, home: t.TempDir()}
	sp, err := newSuper(s, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.sup = sp

	const iterations = 1500
	for i := 0; i < iterations; i++ {
		taken := sp.liveTakenNames(m.ID)
		if !taken["occupied"] {
			t.Fatalf("iteration %d/%d dropped successful occupied reply: got %v", i+1, iterations, taken)
		}
		// Wait for the probe goroutine's deferred slot release before next call.
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			sp.mu.Lock()
			inFlight := len(sp.liveNameProbes[m.ID])
			sp.mu.Unlock()
			if inFlight == 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
}
