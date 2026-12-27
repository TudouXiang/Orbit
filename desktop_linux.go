package main

// Headless Linux systems retain the in-browser command palette.
func (s *Server) startDesktop() func() { return func() {} }
