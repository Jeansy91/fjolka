package musicassistant

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/jeansy91/fjolka/internal/cast"
)

// maxPlayers is how many players are offered.
const maxPlayers = 500

// What Music Assistant answers is read loosely: anything may be null or gone.

type player struct {
	ID           string   `json:"player_id"`
	DisplayName  string   `json:"display_name"`
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Available    bool     `json:"available"`
	Enabled      *bool    `json:"enabled"`
	Hidden       bool     `json:"hide_in_ui"`
	Private      bool     `json:"private"`
	NeedsSetup   bool     `json:"needs_setup"`
	VolumeLevel  *float64 `json:"volume_level"`
	GroupVolume  *float64 `json:"group_volume"`
	Muted        bool     `json:"volume_muted"`
	Features     []string `json:"supported_features"`
	Control      string   `json:"volume_control"`
	ActiveSource string   `json:"active_source"`
	DeviceInfo   struct {
		Model       string         `json:"model"`
		Identifiers map[string]any `json:"identifiers"`
	} `json:"device_info"`
}

func (p player) available() bool { return p.Available && (p.Enabled == nil || *p.Enabled) }

func (p player) listed() bool {
	return p.ID != "" && p.available() && !p.Hidden && !p.Private && !p.NeedsSetup && (p.Type == "player" || p.Type == "group")
}

func (p player) hub() cast.HubPlayer {
	out := cast.HubPlayer{
		ID: p.ID, Name: cmp.Or(p.DisplayName, p.Name, p.ID), Model: p.DeviceInfo.Model, Group: p.Type == "group",
		Available: p.available(), Volume: -1, Muted: p.Muted, ActiveSource: p.ActiveSource,
		VolumeFixed: p.Control == "none" || (p.Type != "group" && !slices.Contains(p.Features, "volume_set")),
	}
	level := p.VolumeLevel
	if out.Group {
		level = cmp.Or(p.GroupVolume, p.VolumeLevel)
	}
	if level != nil {
		out.Volume = max(0, min(*level/100, 1))
	}
	id := func(k string) string { v, _ := p.DeviceInfo.Identifiers[k].(string); return v }
	for _, k := range []string{"cast_uuid", "uuid"} {
		if v := strings.ToLower(strings.ReplaceAll(id(k), "-", "")); v != "" {
			out.CastID = append(out.CastID, v)
		}
	}
	out.IP = id("ip_address")
	return out
}

type queue struct {
	ID        string  `json:"queue_id"`
	Active    *bool   `json:"active"`
	Available *bool   `json:"available"`
	Items     int     `json:"items"`
	Index     *int    `json:"current_index"`
	Elapsed   float64 `json:"elapsed_time"`
	State     string  `json:"state"`
	Ended     bool    `json:"ended"`
	Current   *struct {
		ID string `json:"queue_item_id"`
	} `json:"current_item"`
}

type queueItem struct {
	ID    string `json:"queue_item_id"`
	Media *struct {
		ItemID   string `json:"item_id"`
		Provider string `json:"provider"`
		Mappings []struct {
			ItemID   string `json:"item_id"`
			Instance string `json:"provider_instance"`
		} `json:"provider_mappings"`
	} `json:"media_item"`
}

// trackID is Fjolka's ID of a queue item, 0 for a song from elsewhere.
func (i queueItem) trackID(instance string) int64 {
	if i.Media == nil {
		return 0
	}
	parse := func(item, from string) int64 {
		rest, ok := strings.CutPrefix(item, "tr-")
		if !ok || from != instance {
			return 0
		}
		id, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || id < 0 {
			return 0
		}
		return id
	}
	for _, m := range i.Media.Mappings {
		if id := parse(m.ItemID, m.Instance); id != 0 {
			return id
		}
	}
	return parse(i.Media.ItemID, i.Media.Provider)
}

// NewHub controls the Music Assistant at url, in which Fjolka is the source
// instance, without a stored configuration; for tests.
func NewHub(url, token, instance string) cast.Hub {
	return link{client: client{url: url, token: token}, instance: instance, svc: New(nil, nil, nil, nil)}
}

// link is the Music Assistant of one configuration; it implements cast.Hub.
type link struct {
	client
	instance string // Fjolka's source there
	svc      *Service
}

func (l link) players(ctx context.Context) ([]player, error) {
	var list []player
	err := l.call(ctx, "players/all", nil, &list)
	return list, err
}

func (l link) Players(ctx context.Context, refresh bool) ([]cast.HubPlayer, error) {
	if !refresh && l.svc.failedLately(l.url) {
		return nil, ErrUnreachable
	}
	list, err := l.players(ctx)
	// A caller that gave up says nothing about Music Assistant.
	if !errors.Is(ctx.Err(), context.Canceled) {
		l.svc.remember(l.url, err)
	}
	if err != nil {
		return nil, err
	}
	var out []cast.HubPlayer
	for _, p := range list {
		if p.listed() && len(out) < maxPlayers {
			out = append(out, p.hub())
		}
	}
	return out, nil
}

func (l link) Player(ctx context.Context, id string) (*cast.HubPlayer, error) {
	var p *player
	if err := l.call(ctx, "players/get", map[string]any{"player_id": id}, &p); err != nil || p == nil {
		return nil, err
	}
	h := p.hub()
	return &h, nil
}

func (l link) Queue(ctx context.Context, id string) (*cast.HubQueue, error) {
	var q *queue
	if err := l.call(ctx, "player_queues/get", map[string]any{"queue_id": id}, &q); err != nil || q == nil {
		return nil, err
	}
	out := &cast.HubQueue{
		Items: q.Items, Index: -1, Elapsed: max(0, q.Elapsed), State: q.State, Ended: q.Ended,
		Active: q.Active == nil || *q.Active, Available: q.Available == nil || *q.Available,
	}
	if q.Index != nil && *q.Index >= 0 && *q.Index < cast.HubMaxItems {
		out.Index = *q.Index
	}
	if q.Current != nil {
		out.CurrentID = q.Current.ID
	}
	return out, nil
}

func (l link) Items(ctx context.Context, id string, limit, offset int) ([]cast.HubItem, error) {
	var list []queueItem
	if err := l.call(ctx, "player_queues/items", map[string]any{"queue_id": id, "limit": limit, "offset": offset}, &list); err != nil {
		return nil, err
	}
	list = list[:min(len(list), max(limit, 0))]
	out := make([]cast.HubItem, len(list))
	for i, it := range list {
		out[i] = cast.HubItem{ID: it.ID, TrackID: it.trackID(l.instance)}
	}
	return out, nil
}

func (l link) queueCommand(ctx context.Context, command, id string, args map[string]any) error {
	if args == nil {
		args = map[string]any{}
	}
	args["queue_id"] = id
	return l.callWithin(ctx, slowTimeout, "player_queues/"+command, args, nil)
}

func (l link) Clear(ctx context.Context, id string) error {
	return l.queueCommand(ctx, "clear", id, nil)
}

func (l link) Prepare(ctx context.Context, id string) error {
	return errors.Join(
		l.queueCommand(ctx, "repeat", id, map[string]any{"repeat_mode": "off"}),
		l.queueCommand(ctx, "autoplay", id, map[string]any{"autoplay_enabled": false}))
}

func (l link) Add(ctx context.Context, id string, trackIDs []int64, replaceNext bool) error {
	uris := make([]string, len(trackIDs))
	for i, t := range trackIDs {
		uris[i] = l.instance + "://track/tr-" + strconv.FormatInt(t, 10)
	}
	option := "add"
	if replaceNext {
		option = "replace_next"
	}
	return l.queueCommand(ctx, "play_media", id, map[string]any{"media": uris, "option": option, "shuffle": false})
}

func (l link) Delete(ctx context.Context, id, itemID string) error {
	return l.queueCommand(ctx, "delete_item", id, map[string]any{"item_id_or_index": itemID})
}

func (l link) PlayIndex(ctx context.Context, id, itemID string, seek int) error {
	return l.queueCommand(ctx, "play_index", id, map[string]any{"index": itemID, "seek_position": seek})
}

func (l link) Play(ctx context.Context, id string) error {
	return l.queueCommand(ctx, "play", id, nil)
}

func (l link) Pause(ctx context.Context, id string) error {
	return l.queueCommand(ctx, "pause", id, nil)
}

func (l link) Stop(ctx context.Context, id string) error {
	return l.queueCommand(ctx, "stop", id, nil)
}

func (l link) Seek(ctx context.Context, id string, position int) error {
	return l.queueCommand(ctx, "seek", id, map[string]any{"position": position})
}

func (l link) SetVolume(ctx context.Context, id string, level int, group, unmute bool) error {
	command := "players/cmd/volume_set"
	if group {
		command = "players/cmd/group_volume"
	}
	err := l.call(ctx, command, map[string]any{"player_id": id, "volume_level": level}, nil)
	if err == nil && unmute {
		// Not every player can mute.
		_ = l.call(ctx, "players/cmd/volume_mute", map[string]any{"player_id": id, "muted": false}, nil)
	}
	return err
}
