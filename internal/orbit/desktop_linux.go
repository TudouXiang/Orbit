package orbit

// Headless Linux systems retain the in-browser command palette.
func (s *Server) startDesktop() func() { return func() {} }

func (s *Server) activateDesktop(error) bool { return false }
