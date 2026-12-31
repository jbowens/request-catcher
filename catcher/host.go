package catcher

import "sync"

// Host represents a host on which we've received requests.
type Host struct {
	Host      string
	broadcast chan *CaughtRequest

	// clients is a map from the pointer to the websocket
	// connection to the pointer to the corresponding client
	// struct. It's a sync.Map because sync.Map.Range doesn't
	// need to keep a mutex locked during iteration, which
	// is good for us if a client is being slow to respond.
	clients sync.Map // map[*websocket.Conn]*client

	// clientCount is the number of registered clients. It's protected
	// by Catcher.hostsMu.
	clientCount int

	// closed is closed once the host's last client is gone and the host
	// has been removed from the Catcher.
	closed chan struct{}
}

func newHost(host string) *Host {
	hostObj := &Host{
		Host:      host,
		broadcast: make(chan *CaughtRequest),
		closed:    make(chan struct{}),
	}
	go hostObj.broadcaster()
	return hostObj
}

func (h *Host) broadcaster() {
	for {
		select {
		case req := <-h.broadcast:
			h.clients.Range(func(_, untypedClient interface{}) bool {
				typedClient := untypedClient.(*client)
				select {
				case typedClient.output <- req:
				case <-typedClient.closed:
				}
				return true
			})
		case <-h.closed:
			return
		}
	}
}
