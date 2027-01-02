package cast

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrUnreachable means no Cast device answered at an address.
	ErrUnreachable = errors.New("no Chromecast answers at this address")
	// ErrNoDevice means an unknown device ID.
	ErrNoDevice = errors.New("unknown device")
	// ErrTooMany means the list of manual devices is full.
	ErrTooMany = errors.New("too many devices")
)

const (
	castPort   = 8009
	eurekaPort = 8008
	manualKey  = "cast_devices"
	maxManual  = 32
)

// DeviceInfo is a device as the API lists it.
type DeviceInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Model  string `json:"model"`
	Kind   string `json:"kind"`
	Manual bool   `json:"manual"`
	InUse  bool   `json:"inUse"`
	// Host is only filled for admins.
	Host string `json:"host,omitempty"`
	// Via names the hub a device is reached through.
	Via string `json:"via,omitempty"`
}

// manualDevice is a device an admin entered, as stored in the settings.
type manualDevice struct {
	ID    string `json:"id"`
	Host  string `json:"host"`
	Addr  string `json:"addr"` // the address at the time of adding
	Name  string `json:"name"`
	Model string `json:"model"`
	Kind  string `json:"kind"`
}

type seenDevice struct {
	Device
	seen time.Time
}

// entry is a device as known to the server: found, entered, or both.
type entry struct {
	Device
	manual bool
	host   string // as the admin entered it
	addr   string // of a manual device, when it was added
	found  bool
}

// discover runs one mDNS query; callers during a running one wait for it.
func (m *Manager) discover(ctx context.Context) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	wait := m.querying
	if wait == nil {
		wait = make(chan struct{})
		m.querying = wait
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			res := m.o.Browse(m.ctx)
			now := m.o.Now()
			m.mu.Lock()
			defer m.mu.Unlock()
			m.sendFailed = !res.Sent
			m.lastQuery = now
			for _, d := range res.Devices {
				m.answered = true
				if _, ok := m.found[d.ID]; ok || len(m.found) < maxInstances {
					m.found[d.ID] = seenDevice{Device: d, seen: now}
				}
			}
			m.querying = nil
			close(wait)
		}()
	}
	m.mu.Unlock()
	select {
	case <-wait:
	case <-ctx.Done():
	}
}

func (m *Manager) manualDevices(ctx context.Context) ([]manualDevice, error) {
	v, err := m.o.Store.Get(ctx, manualKey, "")
	if err != nil || v == "" {
		return nil, err
	}
	var out []manualDevice
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		m.o.Log.Warn("ignoring unreadable list of cast devices", "err", err)
		return nil, nil
	}
	return out, nil
}

func (m *Manager) entries(ctx context.Context) ([]entry, error) {
	manual, err := m.manualDevices(ctx)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	byID := map[string]*entry{}
	for id, d := range m.found {
		if m.o.Now().Sub(d.seen) > m.o.Timing.CacheTTL {
			delete(m.found, id)
			continue
		}
		byID[id] = &entry{Device: d.Device, found: true}
	}
	m.mu.Unlock()
	for _, md := range manual {
		e := byID[md.ID]
		if e == nil {
			// Entered without knowing the ID: the same address is the same device.
			if ip, err := netip.ParseAddr(md.Addr); err == nil && strings.HasPrefix(md.ID, "manual-") {
				for id, f := range byID {
					if f.found && !f.manual && f.Port == castPort && slices.Contains(f.Addrs, ip) {
						delete(byID, id)
						e = f
						e.ID = md.ID
						byID[md.ID] = e
						break
					}
				}
			}
		}
		if e == nil {
			e = &entry{Device: Device{ID: md.ID, Name: md.Name, Model: md.Model, Kind: md.Kind, Port: castPort}}
			byID[md.ID] = e
		}
		e.manual, e.host, e.addr = true, md.Host, md.Addr
	}
	out := make([]entry, 0, len(byID))
	for _, e := range byID {
		out = append(out, *e)
	}
	slices.SortFunc(out, func(a, b entry) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// Devices lists the devices. discovery is "ok", or "none" when the query could
// not be sent or nothing ever answered. withHost adds the addresses.
func (m *Manager) Devices(ctx context.Context, refresh, withHost bool) ([]DeviceInfo, string, error) {
	m.mu.Lock()
	stale := m.lastQuery.IsZero() || m.o.Now().Sub(m.lastQuery) > m.o.Timing.QueryAge || m.querying != nil
	m.mu.Unlock()
	if refresh || stale {
		m.discover(ctx)
	}
	entries, err := m.entries(ctx)
	if err != nil {
		return nil, "", err
	}
	players := m.hubPlayers(ctx, refresh)
	m.mu.Lock()
	defer m.mu.Unlock()
	state := "ok"
	if m.sendFailed || !m.answered {
		state = "none"
	}
	out := make([]DeviceInfo, 0, len(entries))
	for _, e := range entries {
		// A device the hub lists is shown once, unless somebody casts to it directly.
		if m.byDevice[e.ID] == nil && slices.ContainsFunc(players, func(p HubPlayer) bool { return p.same(e) }) {
			continue
		}
		d := DeviceInfo{ID: e.ID, Name: e.Name, Model: e.Model, Kind: e.Kind, Manual: e.manual}
		if s := m.byDevice[e.ID]; s != nil {
			d.InUse = s.isBusy()
		}
		if withHost {
			if e.manual {
				d.Host = e.host
			} else if len(e.Addrs) > 0 {
				d.Host = e.Addrs[0].String()
			}
		}
		out = append(out, d)
	}
	for _, p := range players {
		d := DeviceInfo{ID: hubPrefix + p.ID, Name: p.Name, Model: p.Model, Kind: p.kind(entries), Via: viaHub}
		if s := m.byDevice[d.ID]; s != nil {
			d.InUse = s.isBusy()
		}
		if withHost {
			d.Host = p.IP
		}
		out = append(out, d)
	}
	return out, state, nil
}

// device returns a known device, looking around once if it is unknown.
func (m *Manager) device(ctx context.Context, id string) (entry, error) {
	for attempt := 0; ; attempt++ {
		entries, err := m.entries(ctx)
		if err != nil {
			return entry{}, err
		}
		for _, e := range entries {
			if e.ID == id {
				return e, nil
			}
		}
		if attempt > 0 {
			return entry{}, ErrNoDevice
		}
		m.discover(ctx)
	}
}

// DeviceHint is what the caller knows about a device it adds. It only fills in
// what the device doesn't say itself.
type DeviceHint struct {
	Name  string
	Model string
	Kind  string // "video" or "audio"; anything else is ignored
}

// AddManual stores a device by IP address or host name.
func (m *Manager) AddManual(ctx context.Context, host string, hint DeviceHint) (DeviceInfo, error) {
	host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "["), "]")
	if !validHost(host) {
		return DeviceInfo{}, ErrAddress
	}
	ctx, cancel := context.WithTimeout(ctx, 4*m.o.Timing.Probe)
	defer cancel()
	addrs, err := resolve(ctx, host, m.manualAllowed)
	if err != nil {
		return DeviceInfo{}, err
	}
	md, ok := m.eureka(ctx, addrs[0])
	if !ok {
		c, err := m.probeTLS(ctx, addrs[0])
		if err != nil {
			return DeviceInfo{}, ErrUnreachable
		}
		_ = c.Close()
		sum := sha256.Sum256([]byte(strings.ToLower(host)))
		md = manualDevice{ID: "manual-" + hex.EncodeToString(sum[:8])}
	}
	md.Host, md.Addr = host, addrs[0].String()
	if md.Name == "" {
		md.Name = cleanName(hint.Name)
	}
	if md.Name == "" {
		md.Name = host
	}
	if md.Model == "" {
		md.Model = cleanName(hint.Model)
	}
	if md.Kind == "" && (hint.Kind == "video" || hint.Kind == "audio") {
		md.Kind = hint.Kind
	}
	if md.Kind == "" {
		md.Kind = "video"
	}
	m.storeMu.Lock()
	defer m.storeMu.Unlock()
	list, err := m.manualDevices(ctx)
	if err != nil {
		return DeviceInfo{}, err
	}
	list = slices.DeleteFunc(list, func(d manualDevice) bool { return d.ID == md.ID || strings.EqualFold(d.Host, host) })
	if len(list) >= maxManual {
		return DeviceInfo{}, ErrTooMany
	}
	if err := m.saveManual(ctx, append(list, md)); err != nil {
		return DeviceInfo{}, err
	}
	return DeviceInfo{ID: md.ID, Name: md.Name, Model: md.Model, Kind: md.Kind, Manual: true, Host: md.Host}, nil
}

// RemoveManual removes a device an admin entered.
func (m *Manager) RemoveManual(ctx context.Context, id string) error {
	m.storeMu.Lock()
	defer m.storeMu.Unlock()
	list, err := m.manualDevices(ctx)
	if err != nil {
		return err
	}
	n := len(list)
	list = slices.DeleteFunc(list, func(d manualDevice) bool { return d.ID == id })
	if len(list) == n {
		return ErrNoDevice
	}
	return m.saveManual(ctx, list)
}

func (m *Manager) saveManual(ctx context.Context, list []manualDevice) error {
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return m.o.Store.Set(ctx, manualKey, string(b))
}

func validHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return ip.Zone() == ""
	}
	for _, r := range h {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '.' && r != '_' {
			return false
		}
	}
	return true
}

func (m *Manager) probeTLS(ctx context.Context, ip netip.Addr) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, m.o.Timing.Probe)
	defer cancel()
	return dialTLS(ctx, m.o.Dial, netip.AddrPortFrom(ip, m.castPort).String())
}

// eureka asks a device for its name, model and ID. Kind is empty if it doesn't
// say whether it has a display.
func (m *Manager) eureka(ctx context.Context, ip netip.Addr) (manualDevice, bool) {
	ctx, cancel := context.WithTimeout(ctx, m.o.Timing.Probe)
	defer cancel()
	u := "http://" + netip.AddrPortFrom(ip, m.eurekaPort).String() + "/setup/eureka_info?params=name,device_info"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return manualDevice{}, false
	}
	client := &http.Client{
		Transport:     &http.Transport{DialContext: m.o.Dial, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return manualDevice{}, false
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return manualDevice{}, false
	}
	var info struct {
		Name       string `json:"name"`
		DeviceInfo struct {
			ModelName    string `json:"model_name"`
			UDN          string `json:"ssdp_udn"`
			Capabilities struct {
				Display *bool `json:"display_supported"`
			} `json:"capabilities"`
		} `json:"device_info"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&info); err != nil {
		return manualDevice{}, false
	}
	id := deviceID(info.DeviceInfo.UDN)
	if id == "" {
		sum := sha256.Sum256([]byte(ip.String() + ":" + strconv.Itoa(int(m.castPort))))
		id = "manual-" + hex.EncodeToString(sum[:8])
	}
	kind := ""
	if d := info.DeviceInfo.Capabilities.Display; d != nil {
		kind = "video"
		if !*d {
			kind = "audio"
		}
	}
	return manualDevice{ID: id, Name: cleanName(info.Name), Model: cleanName(info.DeviceInfo.ModelName), Kind: kind}, true
}

// dialDevice connects to the first address of a device that answers. The
// address rules are checked again here, and names are resolved anew.
func (m *Manager) dialDevice(ctx context.Context, e entry) (net.Conn, error) {
	var addrs []netip.AddrPort
	for _, ip := range e.Addrs {
		if m.discoveredAllowed(ip) {
			addrs = append(addrs, netip.AddrPortFrom(ip, e.Port))
		}
	}
	if len(addrs) == 0 && e.manual {
		ips, err := resolve(ctx, e.host, m.manualAllowed)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			addrs = append(addrs, netip.AddrPortFrom(ip, m.castPort))
		}
	}
	err := ErrUnreachable
	for _, a := range addrs {
		c, derr := dialTLS(ctx, m.o.Dial, a.String())
		if derr == nil {
			return c, nil
		}
		err = derr
	}
	return nil, err
}
