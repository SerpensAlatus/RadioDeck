package network

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"sync"
	"time"
)

// Engine uses one independent stream per outgoing connection. Run calls up
// only after the remote connection is confirmed and returns on link loss.
type Engine interface {
	Tables(context.Context) (Tables, error)
	Run(ctx context.Context, node Node, up func()) error
}

type Tables struct {
	Local  string   `json:"local"`
	Ports  []string `json:"ports"`
	Nodes  []string `json:"nodes"`
	Routes []string `json:"routes"`
	Links  []string `json:"links"`
	Users  []string `json:"users"`
}

type Remote struct {
	Node
	Key   string     `json:"id"`
	Map   string     `json:"map,omitempty"`
	State string     `json:"state"`
	Error string     `json:"error,omitempty"`
	Next  *time.Time `json:"next,omitempty"`
}

type Status struct {
	Demo         bool       `json:"demo"`
	Enabled      bool       `json:"enabled"`
	AllowConnect bool       `json:"allow_connect"`
	Online       bool       `json:"online"`
	Error        string     `json:"error,omitempty"`
	Updated      *time.Time `json:"updated,omitempty"`
	Tables       Tables     `json:"tables"`
	Remotes      []Remote   `json:"remotes"`
	Revision     string     `json:"revision"`
}

type Request struct {
	Action   string `json:"action"`
	Revision string `json:"revision"`
	ID       string `json:"id"`
	Node     Node   `json:"node"`
	Confirm  bool   `json:"confirm"`
}

type link struct {
	state, message string
	next           *time.Time
	cancel         context.CancelFunc
	done           chan struct{}
}

type Manager struct {
	op     sync.Mutex // ordered mutations, never held by I/O workers
	mu     sync.Mutex
	path   string
	engine Engine
	nodes  []Node
	status Status
	links  map[string]*link
	ctx    context.Context
	stop   context.CancelFunc
	wake   chan struct{}
	wg     sync.WaitGroup
}

func New(path string, engine Engine, allow bool) (*Manager, error) {
	nodes, err := load(path)
	if err != nil {
		return nil, err
	}
	return newManager(path, nodes, engine, allow), nil
}

func newManager(path string, nodes []Node, engine Engine, allow bool) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	_, demo := engine.(demoEngine)
	m := &Manager{ctx: ctx, stop: cancel, path: path, engine: engine, nodes: nodes,
		links: make(map[string]*link), wake: make(chan struct{}, 1),
		status: Status{Demo: demo, Enabled: engine != nil, AllowConnect: engine != nil && allow, Revision: rand.Text()}}
	if engine != nil {
		m.wg.Go(m.poll)
	}
	return m
}

func (m *Manager) Close() {
	m.op.Lock()
	defer m.op.Unlock()
	m.stop()
	m.wg.Wait()
}

func (m *Manager) Snapshot() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.status
	s.Remotes = make([]Remote, 0, len(m.nodes))
	for _, n := range m.nodes {
		r := Remote{Node: n, Key: n.ID(), Map: n.mapping(), State: "idle"}
		if l := m.links[r.Key]; l != nil {
			r.State, r.Error, r.Next = l.state, l.message, l.next
		}
		s.Remotes = append(s.Remotes, r)
		if s.Demo && r.State == "connected" {
			s.Tables.Links = append(s.Tables.Links, r.Call+" · "+r.Kind+" · Simulation")
			s.Tables.Users = append(s.Tables.Users, "SIM > "+r.Call)
		}
	}
	return s
}

func (m *Manager) refresh() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) poll() {
	for m.ctx.Err() == nil {
		tables, err := m.engine.Tables(m.ctx)
		m.mu.Lock()
		delay := 20 * time.Second
		m.status.Online = err == nil
		if err == nil {
			now := time.Now().UTC()
			m.status.Updated = &now
			m.status.Tables = tables
			m.status.Error = ""
		} else {
			m.status.Error = err.Error()
			delay = 10 * time.Second
		}
		m.mu.Unlock()
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(delay):
		case <-m.wake:
		}
	}
}

var ErrStale = errors.New("Node-Liste geändert. Bitte Auswahl erneut prüfen")

func (m *Manager) Execute(r Request) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.ctx.Err() != nil {
		return errors.New("Netzwerk beendet")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.Action == "refresh" {
		m.refresh()
		return nil
	}
	if r.Revision != m.status.Revision {
		return ErrStale
	}
	pos := slices.IndexFunc(m.nodes, func(n Node) bool { return n.ID() == r.ID })
	if pos < 0 && (r.Action != "save" || r.ID != "") {
		return errors.New("Unbekannter Node")
	}
	l := m.links[r.ID]
	active := l != nil && l.state != "stopped"
	switch r.Action {
	case "save", "delete":
		if active {
			return errors.New("Verbindung zuerst trennen")
		}
		nodes := slices.Clone(m.nodes)
		if r.Action == "delete" {
			nodes = slices.Delete(nodes, pos, pos+1)
		} else if pos < 0 {
			nodes = append(nodes, r.Node)
		} else {
			nodes[pos] = r.Node
		}
		if err := validateNodes(nodes); err != nil {
			return err
		}
		if !m.status.Demo {
			if err := persist(m.path, nodes); err != nil {
				return errors.New("Node-Datei konnte nicht gespeichert werden")
			}
		}
		m.nodes = nodes
		delete(m.links, r.ID)
	case "connect":
		if !m.status.AllowConnect {
			return errors.New("LinBPQ-Verbindungen sind nicht freigegeben")
		}
		if !r.Confirm {
			return errors.New("Verbindung muss bestätigt werden")
		}
		if active {
			return errors.New("Verbindung läuft bereits")
		}
		node := m.nodes[pos]
		ctx, cancel := context.WithCancel(m.ctx)
		l = &link{state: "connecting", cancel: cancel, done: make(chan struct{})}
		m.links[r.ID] = l
		m.wg.Go(func() { m.supervise(ctx, node, l) })
	case "disconnect":
		if l == nil {
			return errors.New("Keine Verbindung")
		}
		l.cancel()
		m.mu.Unlock()
		<-l.done
		m.mu.Lock()
		delete(m.links, r.ID)
		m.refresh()
	default:
		return errors.New("Unbekannte Netzwerkaktion")
	}
	m.status.Revision = rand.Text()
	return nil
}

func (m *Manager) supervise(ctx context.Context, n Node, l *link) {
	defer close(l.done)
	defer l.cancel()
	delay := 10 * time.Second
	for ctx.Err() == nil {
		m.mu.Lock()
		l.state, l.message, l.next = "connecting", "", nil
		m.mu.Unlock()
		err := m.engine.Run(ctx, n, func() {
			m.mu.Lock()
			l.state = "connected"
			delay = 10 * time.Second
			m.mu.Unlock()
			m.refresh()
		})
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		l.message = "Verbindung beendet"
		if err != nil {
			l.message = err.Error()
		}
		m.refresh()
		if !n.Retry {
			l.state = "stopped"
			m.mu.Unlock()
			return
		}
		next := time.Now().UTC().Add(delay)
		l.state, l.next = "waiting", &next
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 5*time.Minute)
	}
}
