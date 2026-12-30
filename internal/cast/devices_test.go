package cast

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestAddressFilter(t *testing.T) {
	for _, c := range []struct {
		ip                 string
		discovered, manual bool
	}{
		{"192.168.1.20", true, true},
		{"10.0.0.5", true, true},
		{"172.16.3.4", true, true},
		{"fd12::1", true, true},
		{"::ffff:192.168.1.2", true, true},
		{"169.254.10.10", true, false},
		{"fe80::1", true, false},
		{"169.254.169.254", false, false},
		{"fd00:ec2::254", false, false},
		{"127.0.0.1", false, false},
		{"::1", false, false},
		{"0.0.0.0", false, false},
		{"224.0.0.251", false, false},
		{"8.8.8.8", false, false},
		{"100.64.0.1", false, false},
		{"2001:4860:4860::8888", false, false},
	} {
		ip := netip.MustParseAddr(c.ip)
		if discoveredAddr(ip) != c.discovered || manualAddr(ip) != c.manual {
			t.Errorf("%s: discovered %v, manual %v", c.ip, discoveredAddr(ip), manualAddr(ip))
		}
	}
	for _, h := range []string{"127.0.0.1", "8.8.8.8", "169.254.169.254", "localhost"} {
		if _, err := resolve(context.Background(), h, manualAddr); !errors.Is(err, ErrAddress) {
			t.Errorf("resolve %s: %v", h, err)
		}
	}
	for _, h := range []string{"", "a/b", "host:80", "a b", "fe80::1%eth0", "x@y"} {
		if validHost(h) {
			t.Errorf("host %q accepted", h)
		}
	}
}

func name(t *testing.T, s string) dnsmessage.Name {
	n, err := dnsmessage.NewName(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// packet is an mDNS answer of one device.
func packet(t *testing.T, label, host string, ip [4]byte, port uint16, txt ...string) []byte {
	t.Helper()
	inst := label + "." + service
	h := func(n string, typ dnsmessage.Type) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: name(t, n), Type: typ, Class: dnsmessage.ClassINET, TTL: 120}
	}
	m := dnsmessage.Message{
		Header:  dnsmessage.Header{Response: true},
		Answers: []dnsmessage.Resource{{Header: h(service, dnsmessage.TypePTR), Body: &dnsmessage.PTRResource{PTR: name(t, inst)}}},
		Additionals: []dnsmessage.Resource{
			{Header: h(inst, dnsmessage.TypeSRV), Body: &dnsmessage.SRVResource{Target: name(t, host), Port: port}},
			{Header: h(inst, dnsmessage.TypeTXT), Body: &dnsmessage.TXTResource{TXT: txt}},
			{Header: h(host, dnsmessage.TypeA), Body: &dnsmessage.AResource{A: ip}},
		},
	}
	b, err := m.Pack() // compresses names
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseAnswers(t *testing.T) {
	from := netip.MustParseAddr("192.168.1.9")
	rs := newRecords()
	tv := packet(t, "Chromecast-abc", "abc.local.", [4]byte{192, 168, 1, 20}, 8009, "id=ABC123", "fn=Living\x00 Room\u202e", "md=Chromecast", "ca=4101")
	rs.add(tv, from)
	rs.add(tv, from) // the same answer on a second interface
	rs.add(packet(t, "Chromecast-abc", "abc.local.", [4]byte{10, 0, 0, 20}, 8009, "id=ABC123", "fn=Living Room", "md=Chromecast", "ca=4101"), from)
	rs.add(packet(t, "Google-Cast-Group-1", "grp.local.", [4]byte{192, 168, 1, 21}, 32187, "id=grp1", "fn=Everywhere", "ca=199204"), from)
	rs.add(packet(t, "Mini", "mini.local.", [4]byte{8, 8, 8, 8}, 8009, "id=m1", "fn=Kitchen", "ca=199172"), from) // public address: the sender's counts
	rs.add(packet(t, "Evil", "evil.local.", [4]byte{127, 0, 0, 1}, 8009, "id=e1"), netip.MustParseAddr("127.0.0.1"))
	d := map[string]Device{}
	for _, x := range rs.devices() {
		d[x.ID] = x
	}
	if len(d) != 3 {
		t.Fatalf("devices = %+v", d)
	}
	// Two addresses of one device are merged into one entry.
	if x := d["abc123"]; x.Name != "Living Room" || x.Kind != "video" || x.Port != 8009 || x.Model != "Chromecast" || len(x.Addrs) != 2 {
		t.Errorf("tv = %+v", x)
	}
	if x := d["grp1"]; x.Kind != "group" || x.Port != 32187 {
		t.Errorf("group = %+v", x)
	}
	if x := d["m1"]; x.Kind != "audio" || x.Addrs[0] != from {
		t.Errorf("mini = %+v", x)
	}
}

func TestParseGarbage(t *testing.T) {
	from := netip.MustParseAddr("192.168.1.9")
	rs := newRecords()
	good := packet(t, "a", "a.local.", [4]byte{192, 168, 1, 20}, 8009, "id=a")
	for i := range good {
		rs.add(good[:i], from) // truncated
	}
	for i := range good {
		b := append([]byte(nil), good...)
		b[i] ^= 0xff
		rs.add(b, from)
	}
	rs.add(nil, from)
	rs.add([]byte("not dns at all, just some text"), from)
	// A name that points to itself.
	loop := make([]byte, 12, 32)
	binary.BigEndian.PutUint16(loop[2:], 0x8400)
	binary.BigEndian.PutUint16(loop[6:], 1)
	loop = append(loop, 0xc0, 12, 0, 12, 0, 1, 0, 0, 0, 1, 0, 2, 0xc0, 12)
	rs.add(loop, from)
	// Records counts that promise more than there is.
	binary.BigEndian.PutUint16(loop[6:], 65535)
	rs.add(loop, from)
	_ = rs.devices()
}

func TestFrames(t *testing.T) {
	m := message{Source: "a", Destination: "b", Namespace: nsMedia, Payload: `{"type":"PLAY"}`}
	b, err := encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := decode(b[4:]); err != nil || got != m {
		t.Errorf("decode = %+v %v", got, err)
	}
	for i := 4; i < len(b); i++ {
		_, _ = decode(b[4:i])
	}
	if _, err := decode([]byte{0x32, 0xff, 0xff, 0xff, 0xff, 0x0f}); err == nil {
		t.Error("overlong string accepted")
	}
	if _, err := encode(message{Payload: string(make([]byte, maxFrame))}); err == nil {
		t.Error("oversized frame")
	}
}

func TestDiscoveryCacheAndSharing(t *testing.T) {
	var mu sync.Mutex
	n, found := 0, true
	release := make(chan struct{})
	r := newRig(t, func(o *Options, _ *fake) {
		o.Browse = func(context.Context) BrowseResult {
			<-release
			mu.Lock()
			defer mu.Unlock()
			n++
			if !found {
				return BrowseResult{}
			}
			return BrowseResult{Sent: true, Devices: []Device{{ID: "x", Name: "X", Port: 8009}}}
		}
	})
	listed := make(chan struct{})
	go func() {
		defer close(listed)
		if d, state, err := r.m.Devices(context.Background(), true, false); err != nil || state != "ok" || len(d) != 1 {
			t.Errorf("%v %s %v", d, state, err)
		}
	}()
	r.wait("query", func() bool {
		r.m.mu.Lock()
		defer r.m.mu.Unlock()
		return r.m.querying != nil
	})
	// More callers while it runs join it; a cancelled one doesn't wait.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for range 4 {
		r.m.discover(gone)
	}
	close(release)
	<-listed
	mu.Lock()
	queries := n
	found = false
	mu.Unlock()
	if queries != 1 {
		t.Errorf("%d queries for 5 callers", queries)
	}
	// Unseen for a few minutes: gone. A query that can't be sent says so.
	if d, state, _ := r.m.Devices(context.Background(), true, false); len(d) != 1 || state != "none" {
		t.Errorf("cached: %v %s", d, state)
	}
	r.clock.add(r.m.o.Timing.CacheTTL + 1)
	if d, _, _ := r.m.Devices(context.Background(), true, false); len(d) != 0 {
		t.Errorf("expired: %v", d)
	}
	if _, err := r.m.Play(context.Background(), 1, PlayRequest{DeviceID: "nope", Items: items(1)}); !errors.Is(err, ErrNoDevice) {
		t.Errorf("unknown device: %v", err)
	}
}

func TestManualDevices(t *testing.T) {
	eureka := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"name":"Office","device_info":{"model_name":"Nest Audio","ssdp_udn":"0000-FA-KE","capabilities":{"display_supported":false}}}`))
	}))
	defer eureka.Close()
	port := eureka.Listener.Addr().(*net.TCPAddr).AddrPort().Port()
	var devices []Device
	r := newRig(t, func(o *Options, _ *fake) {
		o.Browse = func(context.Context) BrowseResult { return BrowseResult{Sent: true, Devices: devices} }
	})
	r.m.eurekaPort = port
	ctx := context.Background()
	d, err := r.m.AddManual(ctx, "127.0.0.1", DeviceHint{Name: "ignored", Model: "ignored", Kind: "video"})
	if err != nil || d.ID != "0000fake" || d.Name != "Office" || d.Model != "Nest Audio" || d.Kind != "audio" || !d.Manual {
		t.Fatalf("add = %+v %v", d, err)
	}
	// Found by mDNS too: one entry.
	devices = []Device{{ID: "0000fake", Name: "Office speaker", Kind: "audio", Port: r.f.port(), Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}}
	list, _, err := r.m.Devices(ctx, true, true)
	if err != nil || len(list) != 1 || !list[0].Manual || list[0].Name != "Office speaker" || list[0].Host != "127.0.0.1" {
		t.Fatalf("merged = %+v %v", list, err)
	}
	if err := r.m.RemoveManual(ctx, "0000fake"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.RemoveManual(ctx, "0000fake"); !errors.Is(err, ErrNoDevice) {
		t.Errorf("remove twice: %v", err)
	}

	// No eureka_info: a TLS connection on the Cast port is enough.
	eureka.Close()
	d, err = r.m.AddManual(ctx, "127.0.0.1", DeviceHint{Name: "Bedroom", Model: " Nest\n Hub ", Kind: "group"})
	if err != nil || d.Name != "Bedroom" || d.ID == "" || d.Model != "Nest Hub" || d.Kind != "video" {
		t.Fatalf("fallback = %+v %v", d, err)
	}
	d, err = r.m.AddManual(ctx, "127.0.0.1", DeviceHint{Name: "Bedroom", Model: "Nest Mini", Kind: "audio"})
	if err != nil || d.Model != "Nest Mini" || d.Kind != "audio" {
		t.Fatalf("hinted = %+v %v", d, err)
	}
	// Same address as the found one: still listed once, and playable.
	list, _, _ = r.m.Devices(ctx, true, false)
	// The fake's port is not the standard one, so merge by address doesn't apply here.
	if len(list) != 2 {
		t.Errorf("list = %+v", list)
	}
	st, err := r.m.Play(ctx, 1, PlayRequest{DeviceID: d.ID, Items: items(1), Play: true, Quality: "original", Base: "http://pi:8090"})
	if err != nil || st.DeviceName != "Bedroom" {
		t.Fatalf("play: %+v %v", st, err)
	}
	r.playing(0)

	_ = r.f.ln.Close()
	if _, err := r.m.AddManual(ctx, "127.0.0.1", DeviceHint{}); !errors.Is(err, ErrUnreachable) {
		t.Errorf("nothing there: %v", err)
	}
	r.m.manualAllowed = manualAddr
	if _, err := r.m.AddManual(ctx, "127.0.0.1", DeviceHint{}); !errors.Is(err, ErrAddress) {
		t.Errorf("loopback: %v", err)
	}
}

// A device that says neither its model nor whether it has a display leaves both
// to the hint.
func TestManualDeviceSilentEureka(t *testing.T) {
	eureka := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"name":"Office","device_info":{"ssdp_udn":"0000-FA-KE"}}`))
	}))
	defer eureka.Close()
	r := newRig(t, nil)
	r.m.eurekaPort = eureka.Listener.Addr().(*net.TCPAddr).AddrPort().Port()
	ctx := context.Background()
	d, err := r.m.AddManual(ctx, "127.0.0.1", DeviceHint{Model: "Nest Mini", Kind: "audio"})
	if err != nil || d.Name != "Office" || d.Model != "Nest Mini" || d.Kind != "audio" {
		t.Fatalf("add = %+v %v", d, err)
	}
	d, err = r.m.AddManual(ctx, "127.0.0.1", DeviceHint{Kind: "toaster"})
	if err != nil || d.Model != "" || d.Kind != "video" {
		t.Fatalf("unknown kind = %+v %v", d, err)
	}
}
