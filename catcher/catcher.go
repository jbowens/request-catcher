package catcher

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/mux"
	"github.com/gorilla/websocket"
	"github.com/op/go-logging"
)

type Catcher struct {
	config   *Configuration
	router   *mux.Router
	upgrader websocket.Upgrader
	logger   *logging.Logger

	hostsMu sync.Mutex
	hosts   map[string]*Host

	stats struct {
		processStart       time.Time
		requestsIndex      atomic.Uint64
		requestsCaught     atomic.Uint64
		requestsIgnored    atomic.Uint64
		requestsClientInit atomic.Uint64
	}
}

func NewCatcher(config *Configuration) *Catcher {
	c := &Catcher{
		config: config,
		router: mux.NewRouter(),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			// Compress messages for clients that negotiate permessage-deflate.
			EnableCompression: true,
		},
		logger: logging.MustGetLogger("request-catcher"),

		hosts: make(map[string]*Host),
	}
	c.stats.processStart = time.Now()
	c.router.HandleFunc("/", c.rootHandler).Host(c.config.RootHost)
	c.router.HandleFunc("/", c.indexHandler)
	c.router.HandleFunc("/init-client", c.initClient)
	c.router.PathPrefix("/assets").Handler(http.StripPrefix("/assets",
		withCacheHeaders(staticDir("frontend/dist"))))
	c.router.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		// The favicon's URL isn't versioned, so don't cache it for too long.
		w.Header().Set("Cache-Control", "public, max-age=604800")
		serveStatic(w, r, "frontend/favicon.ico", "frontend/dist/favicon.ico.gz")
	})
	c.router.HandleFunc("/statusz", c.status)
	c.router.NotFoundHandler = http.HandlerFunc(c.catchRequests)
	return c
}

func withCacheHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		oneYear := time.Now().Add(time.Hour * 24 * 365).Format(time.RFC3339)
		w.Header().Set("Cache-Control", "public, max-age=31536000")
		w.Header().Set("Expires", oneYear)
		h.ServeHTTP(w, r)
	})
}

func (c *Catcher) ServeHTTP(rw http.ResponseWriter, req *http.Request) {
	if strings.HasPrefix(req.Host, "www.") {
		rw.Header().Set("Connection", "close")
		url := "https://" + strings.TrimPrefix(req.Host, "www.") + req.URL.String()
		http.Redirect(rw, req, url, http.StatusMovedPermanently)
		return
	}

	c.router.ServeHTTP(rw, req)
}

// addClient registers a new client for the host, creating the host if this is
// its first client.
func (c *Catcher) addClient(hostString string, ws *websocket.Conn) *client {
	hostString = hostWithoutPort(hostString)

	c.hostsMu.Lock()
	host, ok := c.hosts[hostString]
	if !ok {
		host = newHost(hostString)
		c.hosts[hostString] = host
	}
	cl := newClient(c, host, ws)
	host.clients.Store(ws, cl)
	host.clientCount++
	c.hostsMu.Unlock()

	// Start the client only once it's registered, so that it can't be
	// removed before it's been added.
	cl.start()
	return cl
}

// removeClient unregisters a client, and removes its host too if no other
// clients are listening. It must be called exactly once per client.
func (c *Catcher) removeClient(cl *client) {
	c.hostsMu.Lock()
	defer c.hostsMu.Unlock()

	cl.host.clients.Delete(cl.conn)
	cl.host.clientCount--
	if cl.host.clientCount == 0 {
		delete(c.hosts, cl.host.Host)
		close(cl.host.closed)
	}
}

func (c *Catcher) rootHandler(w http.ResponseWriter, r *http.Request) {
	serveStatic(w, r, "frontend/dist/root.html", "frontend/dist/root.html.gz")
}

func (c *Catcher) indexHandler(w http.ResponseWriter, r *http.Request) {
	// Some people mistakenly expect requests to the index of the subdomain
	// to be caught. For now, just catch those as well. Later I should move
	// the index to be hosted at requestcatcher.com.
	c.Catch(r)
	c.stats.requestsIndex.Add(1)
	serveStatic(w, r, "frontend/dist/index.html", "frontend/dist/index.html.gz")
}

func (c *Catcher) catchRequests(w http.ResponseWriter, r *http.Request) {
	if c.Catch(r) {
		c.stats.requestsCaught.Add(1)
		fmt.Fprintf(w, "request caught")
		return
	}
	c.stats.requestsIgnored.Add(1)
	// No one is listening to requests to this subdomain.
	if c.config.RedirectDest != "" {
		http.Redirect(w, r, c.config.RedirectDest, http.StatusSeeOther)
		return
	}
	fmt.Fprintf(w, "request ignored")
}

func (c *Catcher) initClient(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	c.stats.requestsClientInit.Add(1)

	ws, err := c.upgrader.Upgrade(w, r, nil)
	if err != nil {
		c.logger.Error(err.Error())
		return
	}

	cl := c.addClient(r.Host, ws)
	c.logger.Infof("Initialized a new client on host %v", cl.host.Host)
}

func (c *Catcher) Catch(r *http.Request) (caught bool) {
	hostString := hostWithoutPort(r.Host)
	c.hostsMu.Lock()
	host, ok := c.hosts[hostString]
	c.hostsMu.Unlock()

	if !ok {
		// No one is listening, so no reason to catch it.
		return false
	}

	// Broadcast it to everyone listening for requests on this host
	caughtRequest := convertRequest(r)
	select {
	case host.broadcast <- caughtRequest:
		return true
	case <-host.closed:
		// The last client left after we looked up the host.
		return false
	}
}

func (c *Catcher) status(w http.ResponseWriter, r *http.Request) {
	c.hostsMu.Lock()
	countHosts := len(c.hosts)
	c.hostsMu.Unlock()
	fmt.Fprintf(w, "uptime: %d\n", int(time.Since(c.stats.processStart).Seconds()))
	fmt.Fprintf(w, "hosts: %d\n", countHosts)
	fmt.Fprintf(w, "index: %d\n", c.stats.requestsIndex.Load())
	fmt.Fprintf(w, "caught: %d\n", c.stats.requestsCaught.Load())
	fmt.Fprintf(w, "ignored: %d\n", c.stats.requestsIgnored.Load())
	fmt.Fprintf(w, "client-init: %d\n", c.stats.requestsClientInit.Load())
}
