package subsonic

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/auth"
)

func (s *Server) registerSystem() {
	s.register("ping", func(*call) error { return nil })
	s.register("getLicense", func(c *call) error {
		c.resp.License = &License{Valid: true}
		return nil
	})
	s.registerPublic("getOpenSubsonicExtensions", func(c *call) error {
		c.resp.OpenSubsonicExtensions = openSubsonicExtensions
		return nil
	})
	s.register("getMusicFolders", func(c *call) error {
		c.resp.MusicFolders = &MusicFolders{MusicFolder: []MusicFolder{{ID: musicFolderID, Name: libraryName}}}
		return nil
	})
	s.register("getUser", s.getUser)
	s.register("getUsers", s.getUsers)
}

// musicFolderID is the id of the one music folder.
const musicFolderID = 1

// openSubsonicExtensions lists what this server implements beyond the
// original API. Later endpoints add their extensions here.
var openSubsonicExtensions = []OpenSubsonicExtension{
	{Name: "formPost", Versions: []int{1}},
	{Name: "apiKeyAuthentication", Versions: []int{1}},
	{Name: "transcodeOffset", Versions: []int{1}},
	{Name: "songLyrics", Versions: []int{1}},
	{Name: "indexBasedQueue", Versions: []int{1}},
}

func userFor(username string, role auth.Role) User {
	admin := role == auth.RoleAdmin
	return User{
		Username: username, ScrobblingEnabled: true, AdminRole: admin, SettingsRole: admin,
		DownloadRole: true, PlaylistRole: true, StreamRole: true, Folder: []int{musicFolderID},
	}
}

func (s *Server) getUser(c *call) error {
	name := strings.TrimSpace(c.p.str("username"))
	if name == "" || strings.EqualFold(name, c.user.Username) {
		c.resp.User = ptr(userFor(c.user.Username, c.user.Role))
		return nil
	}
	if !c.user.IsAdmin() {
		return &Error{CodeNotAuthorized, "Only admins can look at other users"}
	}
	var username string
	var role auth.Role
	err := s.db.QueryRow(c.ctx(), `SELECT username, role FROM users WHERE username_key = $1`, strings.ToLower(name)).Scan(&username, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound("User")
	}
	if err != nil {
		return err
	}
	c.resp.User = ptr(userFor(username, role))
	return nil
}

func (s *Server) getUsers(c *call) error {
	if !c.user.IsAdmin() {
		return &Error{CodeNotAuthorized, "Only admins can list users"}
	}
	rows, err := s.db.Query(c.ctx(), `SELECT username, role FROM users ORDER BY username_key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := &Users{}
	for rows.Next() {
		var username string
		var role auth.Role
		if err := rows.Scan(&username, &role); err != nil {
			return err
		}
		out.User = append(out.User, userFor(username, role))
	}
	c.resp.Users = out
	return rows.Err()
}

func ptr[T any](v T) *T { return &v }
