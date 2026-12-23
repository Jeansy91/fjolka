package cast

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

const service = "_googlecast._tcp.local."

// Limits for answers from the network, which anybody there can send.
const (
	maxPacket    = 9000
	maxPackets   = 512
	maxInstances = 256
	maxRecords   = 2048
	maxAddrs     = 8
)

// Capability bits of the TXT key "ca".
const (
	capVideo = 1
	capGroup = 32
)

// Device is a Cast receiver.
type Device struct {
	ID    string
	Name  string
	Model string
	// Kind is "video", "audio" or "group".
	Kind  string
	Addrs []netip.Addr
	Port  uint16
}

type srvRecord struct {
	target string
	port   uint16
}

// records collects DNS records from all answers of one query.
type records struct {
	instances map[string]bool
	srv       map[string]srvRecord
	txt       map[string]map[string]string
	a         map[string][]netip.Addr
	// from is the sender of the SRV record, used when no A record came.
	from  map[string]netip.Addr
	count int
}

func newRecords() *records {
	return &records{
		instances: map[string]bool{}, srv: map[string]srvRecord{}, txt: map[string]map[string]string{},
		a: map[string][]netip.Addr{}, from: map[string]netip.Addr{},
	}
}

// add reads one packet. Malformed packets contribute what was readable.
func (rs *records) add(packet []byte, from netip.Addr) {
	var p dnsmessage.Parser
	h, err := p.Start(packet)
	if err != nil || !h.Response || p.SkipAllQuestions() != nil {
		return
	}
	rs.section(&p, from, p.AnswerHeader, p.SkipAnswer)
	if p.SkipAllAuthorities() != nil {
		return
	}
	rs.section(&p, from, p.AdditionalHeader, p.SkipAdditional)
}

func (rs *records) section(p *dnsmessage.Parser, from netip.Addr, header func() (dnsmessage.ResourceHeader, error), skip func() error) {
	for rs.count < maxRecords {
		h, err := header()
		if err != nil {
			return
		}
		rs.count++
		name := strings.ToLower(h.Name.String())
		switch h.Type {
		case dnsmessage.TypePTR:
			r, err := p.PTRResource()
			if err != nil {
				return
			}
			inst := strings.ToLower(r.PTR.String())
			if name == service && len(rs.instances) < maxInstances {
				rs.instances[inst] = true
			}
		case dnsmessage.TypeSRV:
			r, err := p.SRVResource()
			if err != nil {
				return
			}
			if strings.HasSuffix(name, "."+service) && len(rs.srv) < maxInstances {
				rs.srv[name] = srvRecord{target: strings.ToLower(r.Target.String()), port: r.Port}
				rs.from[name] = from
			}
		case dnsmessage.TypeTXT:
			r, err := p.TXTResource()
			if err != nil {
				return
			}
			if strings.HasSuffix(name, "."+service) && len(rs.txt) < maxInstances {
				kv := map[string]string{}
				for _, s := range r.TXT {
					k, v, ok := strings.Cut(s, "=")
					if ok && len(kv) < 32 {
						kv[strings.ToLower(k)] = v
					}
				}
				rs.txt[name] = kv
			}
		case dnsmessage.TypeA:
			r, err := p.AResource()
			if err != nil {
				return
			}
			ip := netip.AddrFrom4(r.A)
			if (len(rs.a) < maxInstances || rs.a[name] != nil) && len(rs.a[name]) < maxAddrs && discoveredAddr(ip) {
				rs.a[name] = append(rs.a[name], ip)
			}
		default:
			if skip() != nil {
				return
			}
		}
	}
}

// devices builds the list of devices, one per ID.
func (rs *records) devices() []Device {
	byID := map[string]*Device{}
	var order []string
	for inst, srv := range rs.srv {
		if !strings.HasSuffix(inst, "."+service) || srv.port == 0 {
			continue
		}
		txt := rs.txt[inst]
		label := strings.TrimSuffix(inst, "."+service)
		id := deviceID(txt["id"])
		if id == "" {
			id = deviceID(label)
		}
		addrs := rs.a[srv.target]
		if len(addrs) == 0 {
			if ip := rs.from[inst]; discoveredAddr(ip) {
				addrs = []netip.Addr{ip}
			}
		}
		if id == "" || len(addrs) == 0 {
			continue
		}
		if d := byID[id]; d != nil {
			d.Addrs = mergeAddrs(d.Addrs, addrs)
			continue
		}
		d := &Device{ID: id, Name: cleanName(txt["fn"]), Model: cleanName(txt["md"]), Kind: kindOf(txt["ca"]), Port: srv.port, Addrs: mergeAddrs(nil, addrs)}
		if d.Name == "" {
			d.Name = cleanName(label)
		}
		byID[id] = d
		order = append(order, id)
	}
	out := make([]Device, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out
}

func mergeAddrs(have, more []netip.Addr) []netip.Addr {
next:
	for _, m := range more {
		for _, h := range have {
			if h == m {
				continue next
			}
		}
		if len(have) < maxAddrs {
			have = append(have, m)
		}
	}
	return have
}

// deviceID normalises an ID (the TXT "id" or the UUID of eureka_info): only
// letters, digits, "-" removed, lower case.
func deviceID(s string) string {
	s = strings.ToLower(strings.ReplaceAll(s, "-", ""))
	if len(s) > 64 {
		return ""
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return ""
		}
	}
	return s
}

func kindOf(ca string) string {
	n, err := strconv.Atoi(ca)
	switch {
	case err != nil:
		return "video"
	case n&capGroup != 0:
		return "group"
	case n&capVideo != 0:
		return "video"
	}
	return "audio"
}

func query() ([]byte, error) {
	name, err := dnsmessage.NewName(service)
	if err != nil {
		return nil, err
	}
	m := dnsmessage.Message{Questions: []dnsmessage.Question{{
		Name: name, Type: dnsmessage.TypePTR,
		Class: dnsmessage.ClassINET | 0x8000, // answer by unicast, please
	}}}
	return m.Pack()
}

// BrowseResult is what one mDNS query found. Sent is false when the query
// could not be sent anywhere.
type BrowseResult struct {
	Devices []Device
	Sent    bool
}

// browse sends one mDNS query on every IPv4 multicast interface and collects
// answers for the given time.
func browse(ctx context.Context, collect time.Duration) BrowseResult {
	msg, err := query()
	if err != nil {
		return BrowseResult{}
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return BrowseResult{}
	}
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		rs   = newRecords()
		sent bool
		n    int
	)
	deadline := time.Now().Add(collect)
	dst := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			var lc net.ListenConfig
			pc, err := lc.ListenPacket(ctx, "udp4", net.JoinHostPort(ipn.IP.String(), "0"))
			if err != nil {
				continue
			}
			p := ipv4.NewPacketConn(pc)
			_ = p.SetMulticastTTL(255)
			if err := p.SetMulticastInterface(&ifi); err != nil {
				_ = pc.Close()
				continue
			}
			if _, err := pc.WriteTo(msg, dst); err != nil || pc.SetReadDeadline(deadline) != nil {
				_ = pc.Close()
				continue
			}
			sent = true
			wg.Add(1)
			go func() {
				defer wg.Done()
				stop := context.AfterFunc(ctx, func() { _ = pc.Close() })
				defer stop()
				defer func() { _ = pc.Close() }()
				buf := make([]byte, maxPacket)
				for {
					size, src, err := pc.ReadFrom(buf)
					if err != nil {
						return
					}
					ua, ok := src.(*net.UDPAddr)
					if !ok || !discoveredAddr(ua.AddrPort().Addr()) {
						continue
					}
					mu.Lock()
					if n < maxPackets {
						n++
						rs.add(buf[:size], ua.AddrPort().Addr().Unmap())
					}
					mu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	return BrowseResult{Devices: rs.devices(), Sent: sent}
}
