package orbit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Service struct {
	Name     string `json:"name"`
	Icon     string `json:"icon"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Unit     string `json:"unit"`
	Remote   int    `json:"remote"`
	Path     string `json:"path,omitempty"`
	Managed  string `json:"managed,omitempty"`
}

type Mount struct {
	Guard   int    `json:"guard,omitempty"`
	Account string `json:"account,omitempty"`
	Local   int    `json:"local"`
	Remote  int    `json:"remote"`
	DNS     string `json:"dns"`
	TCP     bool   `json:"tcp"`
	Expires int64  `json:"expires,omitempty"`
}

type Event struct {
	Time  time.Time `json:"time"`
	Text  string    `json:"text"`
	Error string    `json:"error,omitempty"`
}

type Config struct {
	Gateway    bool               `json:"gateway,omitempty"`
	Workspaces []Workspace        `json:"workspaces,omitempty"`
	Programs   map[string]Program `json:"programs,omitempty"`
	Services   []Service          `json:"services"`
	Mounts     []Mount            `json:"mounts"`
	Events     []Event            `json:"events"`
}

func (s *Server) load() error {
	if s.password == "" {
		if err := s.panel.load(s.file + ".account"); err != nil {
			return err
		}
	}
	b, err := os.ReadFile(s.file)
	if errors.Is(err, os.ErrNotExist) {
		// Only seed recognised applications. Unidentified ports stay in Discovery.
		listeners, _ := discover()
		for _, l := range listeners {
			name, protocol, icon := l.Process, "http", "server"
			switch strings.ToLower(strings.TrimSuffix(l.Process, ".exe")) {
			case "nginx", "apache2", "caddy", "httpd":
				if l.Port == 443 {
					protocol = "https"
				} else if l.Port != 80 && l.Port != 8080 {
					continue
				}
				icon = "globe"
			case "mysql", "mysqld", "mariadbd":
				if l.Port != 3306 {
					continue
				}
				name, protocol, icon = "MySQL", "tcp", "mysql"
			case "postgres", "redis-server", "sqlservr":
				protocol, icon = "tcp", "database"
			case "jellyfin", "syncthing", "grafana", "grafana-server", "code-server":
				if l.Port != 8096 && l.Port != 8384 && l.Port != 3000 && l.Port != 8080 {
					continue
				}
				icon = "cube"
			default:
				continue
			}
			if l.Port != s.port {
				s.config.Services = append(s.config.Services, Service{Name: name, Icon: icon, Port: l.Port, Protocol: protocol, Unit: l.Unit, Remote: l.Port})
			}
		}
		return s.save(s.config)
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &s.config)
}

func (s *Server) save(cfg Config) error {
	dir := filepath.Dir(s.file)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".orbit-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	err = enc.Encode(cfg)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), s.file)
}

// Configurations are immutable once published. Readers can keep a shallow
// copy even if a service operation is in progress on a private copy.
func (s *Server) currentConfig() Config {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	return s.config
}
