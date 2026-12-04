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

// streamDialer opens a fresh multiplexed stream for one purpose on a node.
func streamDialer(open func() (net.Conn, error), kind string) func(ctx context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		c, err := open()
		if err != nil {
			return nil, err
		}
		if _, err := c.Write([]byte(kind + "\n")); err != nil {
			c.Close()
			return nil, err
		}
		return c, nil
	}
}
