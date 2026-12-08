package collie

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/yamux"
)

// The hub and node use these values on the wire.
const (
	nodeConnectPath      = "/api/node/connect"
	nodeUpgradeProtocol  = "collie-node"
	nodeWebSocketUpgrade = "websocket"
	nodeUpgradeRequired  = "upgrade required"
	nodeStreamHerdr      = "herdr"
	nodeStreamHTTP       = "http"
	nodeStreamExt        = "ext"
)

func nodeWebSocketAccept(key string) string {
	const guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	sum := sha1.Sum([]byte(key + guid))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func hasConnectionUpgrade(header http.Header) bool {
	for _, value := range header.Values("Connection") {
		for token := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}

func nodeTunnelConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	cfg.KeepAliveInterval = 15 * time.Second
	return cfg
}

const maxNodeStreamOpens = 4

// streamDialer opens a fresh multiplexed stream for one purpose on a node.
// When ctx can be cancelled, opening and writing the stream-kind header share
// ctx's budget, unexited opens are bounded, and late streams are closed.
func streamDialer(open func() (net.Conn, error), kind string) func(ctx context.Context) (net.Conn, error) {
	header := []byte(kind + "\n")
	sem := make(chan struct{}, maxNodeStreamOpens)
	return func(ctx context.Context) (net.Conn, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		openAndWrite := func() (net.Conn, error) {
			c, err := open()
			if err != nil {
				return nil, err
			}
			if dl, ok := ctx.Deadline(); ok {
				_ = c.SetWriteDeadline(dl)
			}
			if _, err := c.Write(header); err != nil {
				c.Close()
				return nil, err
			}
			if _, ok := ctx.Deadline(); ok {
				_ = c.SetWriteDeadline(time.Time{})
			}
			return c, nil
		}
		if ctx.Done() == nil {
			defer func() { <-sem }()
			return openAndWrite()
		}
		type result struct {
			c   net.Conn
			err error
		}
		ch := make(chan result)
		go func() {
			defer func() { <-sem }()
			c, err := openAndWrite()
			select {
			case ch <- result{c: c, err: err}:
			case <-ctx.Done():
				if c != nil {
					c.Close()
				}
			}
		}()
		select {
		case r := <-ch:
			return r.c, r.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
