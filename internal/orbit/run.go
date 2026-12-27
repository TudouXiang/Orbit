// Package orbit runs the local service manager and its built-in plugins.
package orbit

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var buildVersion = "dev"
var desktopSHA256 string

type Server struct {
	tailControl   tailControlModule
	smart         smartModule
	updateStop    context.CancelFunc
	updatePending atomic.Bool
	previewStates snapshotCache
	activity      activityLog
	health        healthMonitor
	jobs          jobManager
	hub           appHub
	network       networkCenter
	fleet         fleetManager
	activeBridges sync.Map
	guards        map[int]*bridge
	desktop       desktopState
	openWindow    bool
	views         toolViews
	processes     ProcessManager
	operator      string
	keyFile       string
	writeMu       sync.Mutex
	configMu      sync.Mutex
	states        snapshotCache
	units         snapshotCache
	file          string
	port          int
	config        Config
	password      string
	panel         panelLogin
}

// Run starts Orbit using the version and optional companion digest supplied at link time.
func Run(version, desktopPin string) {
	buildVersion, desktopSHA256 = version, desktopPin
	if len(os.Args) == 3 && os.Args[1] == "-check-plugin" {
		if err := checkExtensionFile(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if handleUpdateWorker() {
		return
	}
	base, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	app := &Server{password: os.Getenv("ORBIT_PASSWORD")}
	flag.IntVar(&app.port, "port", 9780, "HTTP port on 127.0.0.1")
	flag.StringVar(&app.file, "config", filepath.Join(base, "Orbit", "services.json"), "configuration file")
	noDesktop := flag.Bool("no-desktop", false, "Disable Windows tray and global hotkey")
	flag.BoolVar(&app.openWindow, "open", false, "Open the native Windows window on launch")
	flag.Parse()
	os.Unsetenv("ORBIT_PASSWORD")
	// Start the first CPU measurement while loading the dashboard.
	go cpuPercent()
	if err := app.load(); err != nil {
		log.Fatal(err)
	}
	app.panel.elevated = elevated()
	if app.panel.elevated && !app.loginEnabled() {
		app.password = rand.Text()
		fmt.Printf("Elevated mode. Login: orbit   Session password: %s\n", app.password)
	}
	app.initOperator()
	server := http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", app.port), Handler: app.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	server.ConnContext = serveConnection
	server.RegisterOnShutdown(app.states.stopStreams)
	ln, err := net.Listen("tcp4", server.Addr)
	if err != nil {
		if !*noDesktop && app.port == 9780 && app.activateDesktop(err) {
			return
		}
		log.Fatal(err)
	}
	log.Printf("Orbit   http://%s   %s", ln.Addr(), app.file)
	if !*noDesktop && app.port == 9780 {
		stopDesktop := app.startDesktop()
		defer stopDesktop()
	}
	app.restoreBridges()
	defer app.finishSharing()
	defer app.views.close()
	defer app.processes.Close()
	app.startApps()
	app.configureSmartClash(app.hub.pluginEnabled("smartclash"))
	defer app.configureSmartClash(false)
	stopHealth := app.startHealth()
	defer stopHealth()
	stopJobs := app.startJobs()
	defer stopJobs()
	stopNetwork := app.startNetwork()
	defer stopNetwork()
	stopFleet := app.startFleet()
	defer stopFleet()
	stopExpiry := app.startExpiry()
	defer stopExpiry()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	app.updateStop = stop
	defer stop()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	defer app.startConfiguredTools(ctx)()
	select {
	case err := <-done:
		log.Print(err)
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if err := server.Shutdown(deadline); err != nil {
			log.Print(err)
		}
	}
}
