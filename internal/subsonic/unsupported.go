package subsonic

// registerUnsupported answers the list methods of features Fjolka doesn't
// have (internet radio, podcasts, shares, chat) with empty lists, so apps
// that ask for them on startup show an empty section instead of an error.
func (s *Server) registerUnsupported() {
	s.register("getInternetRadioStations", func(c *call) error { c.resp.InternetRadioStations = &Empty{}; return nil })
	s.register("getPodcasts", func(c *call) error { c.resp.Podcasts = &Empty{}; return nil })
	s.register("getNewestPodcasts", func(c *call) error { c.resp.NewestPodcasts = &Empty{}; return nil })
	s.register("getShares", func(c *call) error { c.resp.Shares = &Empty{}; return nil })
	s.register("getChatMessages", func(c *call) error { c.resp.ChatMessages = &Empty{}; return nil })
}
