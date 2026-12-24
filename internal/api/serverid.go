package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"github.com/jeansy91/fjolka/internal/logsafe"
)

const settingServerID = "server.id"

// serverIDFor returns the random ID of this installation, which the Android app
// keys its downloads by (docs/android.md, "Offline"). It is created on first
// use; "" when there is no database or it fails.
func (s *Server) serverIDFor(ctx context.Context) string {
	if id := s.serverID.Load(); id != nil {
		return *id
	}
	if s.settings == nil {
		return ""
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails
	id, err := s.settings.GetOrSet(ctx, settingServerID, hex.EncodeToString(b))
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.log.Error("server ID unavailable", "err", logsafe.Err(err))
		}
		return ""
	}
	s.serverID.Store(&id)
	return id
}
