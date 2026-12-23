package cast

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"sync"
	"time"
)

const (
	nsConnection = "urn:x-cast:com.google.cast.tp.connection"
	nsHeartbeat  = "urn:x-cast:com.google.cast.tp.heartbeat"
	nsReceiver   = "urn:x-cast:com.google.cast.receiver"
	nsMedia      = "urn:x-cast:com.google.cast.media"

	senderID   = "sender-fjolka"
	receiverID = "receiver-0"
)

// conn is one connection to a device. Sending never blocks; incoming messages
// arrive on in, which is closed when the connection is gone. The heartbeat is
// handled here.
type conn struct {
	c    net.Conn
	in   chan message
	out  chan []byte
	quit chan struct{}
	once sync.Once
}

// dialTLS connects to a device. Cast devices have self-signed certificates
// with no name to check, so verification is off, for these connections only.
func dialTLS(ctx context.Context, dial dialFunc, addr string) (net.Conn, error) {
	raw, err := dial(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	tc := tls.Client(raw, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) //nolint:gosec // Cast devices use self-signed certificates; the address is limited to the home network
	if err := tc.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return tc, nil
}

func newConn(c net.Conn, ping, dead time.Duration, wg *sync.WaitGroup) *conn {
	cn := &conn{c: c, in: make(chan message, 16), out: make(chan []byte, 64), quit: make(chan struct{})}
	wg.Add(2)
	go func() {
		defer wg.Done()
		cn.write(ping, dead)
	}()
	go func() {
		defer wg.Done()
		cn.read(dead)
	}()
	return cn
}

// send queues a message with a JSON payload.
func (c *conn) send(dest, ns string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	frame, err := encode(message{Source: senderID, Destination: dest, Namespace: ns, Payload: string(b)})
	if err != nil {
		return
	}
	select {
	case c.out <- frame:
	default:
		c.close() // the device reads nothing anymore
	}
}

// close sends what is queued and closes the connection.
func (c *conn) close() { c.once.Do(func() { close(c.quit) }) }

func (c *conn) write(ping, dead time.Duration) {
	defer func() { _ = c.c.Close() }()
	t := time.NewTicker(ping)
	defer t.Stop()
	put := func(b []byte) bool {
		_ = c.c.SetWriteDeadline(time.Now().Add(dead))
		_, err := c.c.Write(b)
		return err == nil
	}
	beat, err := encode(message{Source: senderID, Destination: receiverID, Namespace: nsHeartbeat, Payload: `{"type":"PING"}`})
	if err != nil {
		return
	}
	for {
		select {
		case b := <-c.out:
			if !put(b) {
				return
			}
		case <-t.C:
			if !put(beat) {
				return
			}
		case <-c.quit:
			for {
				select {
				case b := <-c.out:
					if !put(b) {
						return
					}
				default:
					return
				}
			}
		}
	}
}

func (c *conn) read(dead time.Duration) {
	defer close(c.in)
	defer c.close()
	for {
		if c.c.SetReadDeadline(time.Now().Add(dead)) != nil {
			return
		}
		m, err := readFrame(c.c)
		if err != nil {
			return
		}
		if m.Namespace == nsHeartbeat {
			var p struct{ Type string }
			if json.Unmarshal([]byte(m.Payload), &p) == nil && p.Type == "PING" {
				c.send(m.Source, nsHeartbeat, map[string]string{"type": "PONG"})
			}
			continue
		}
		select {
		case c.in <- m:
		case <-c.quit:
			return
		}
	}
}
