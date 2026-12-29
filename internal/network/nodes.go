// Package network manages remote nodes independently of the local TNC.
package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type Node struct {
	Call    string `json:"call"`
	Kind    string `json:"kind"` // axip, axudp, radio or netrom
	Port    int    `json:"port"` // LinBPQ port number
	Host    string `json:"host"`
	UDP     int    `json:"udp"` // remote UDP port
	Retry   bool   `json:"retry"`
	Mailbox string `json:"mailbox,omitempty"`
	Convers string `json:"convers,omitempty"`
	Forward bool   `json:"forward,omitempty"`
}

var callsign = regexp.MustCompile(`^[A-Z0-9]{1,6}(-([0-9]|1[0-5]))?$`)
var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func validHost(host string) bool {
	if host == "" || len(host) > 100 {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Is4() && !ip.IsUnspecified() && !ip.IsMulticast() && host != "255.255.255.255"
	}
	if strings.Trim(host, ".0123456789") == "" {
		return false
	}
	for _, s := range strings.Split(host, ".") {
		if !hostLabel.MatchString(s) {
			return false
		}
	}
	return true
}

func (n *Node) validate() error {
	for _, call := range []*string{&n.Call, &n.Mailbox, &n.Convers} {
		*call = strings.ToUpper(*call)
		if *call != "" && !callsign.MatchString(*call) {
			return errors.New("Ungültiges Rufzeichen oder SSID")
		}
		*call = strings.TrimSuffix(*call, "-0")
	}
	if n.Call == "" {
		return errors.New("Rufzeichen fehlt")
	}
	if n.Forward && n.Mailbox == "" {
		return errors.New("Für Store & Forward die Zielmailbox angeben")
	}
	if n.Kind != "netrom" && (n.Port < 1 || n.Port > 64) {
		return errors.New("LinBPQ-Port muss zwischen 1 und 64 liegen")
	}
	if n.Kind != "axudp" && n.UDP != 0 {
		return errors.New("UDP-Port nur bei AXUDP möglich")
	}
	n.Host = strings.ToLower(n.Host)
	switch n.Kind {
	case "axip", "axudp":
		if !validHost(n.Host) {
			return errors.New("IPv4-Adresse oder Hostname erforderlich")
		}
		if n.Kind == "axudp" && (n.UDP < 1 || n.UDP > 65535) {
			return errors.New("Ungültiger UDP-Zielport")
		}
	case "radio", "netrom":
		if n.Host != "" || (n.Kind == "netrom" && n.Port != 0) {
			return errors.New("Unerwartete Adresse oder Portangabe")
		}
	default:
		return errors.New("Unbekannte Verbindungsart")
	}
	return nil
}

// One record per callsign and path allows separate Internet and radio links.
func (n Node) ID() string { return fmt.Sprintf("%s/%s/%d", n.Call, n.Kind, n.Port) }

func (n Node) mapping() string {
	if n.Kind != "axip" && n.Kind != "axudp" {
		return ""
	}
	call := n.Call
	if !strings.Contains(call, "-") {
		call += "-0"
	}
	line := "MAP " + call + " " + n.Host
	if n.Kind == "axudp" {
		line += fmt.Sprintf(" UDP %d", n.UDP)
	}
	return line + " B"
}

func load(path string) ([]Node, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return []Node{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return nil, err
	}
	var nodes []Node
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&nodes); err != nil || nodes == nil || dec.Decode(new(any)) != io.EOF || len(data) >= 1<<20 {
		return nil, errors.New("Ungültige Node-Datei")
	}
	return nodes, validateNodes(nodes)
}

func validateNodes(nodes []Node) error {
	if len(nodes) > 128 {
		return errors.New("Maximal 128 Node-Einträge")
	}
	for i := range nodes {
		n := &nodes[i]
		if err := n.validate(); err != nil {
			return err
		}
		if slices.ContainsFunc(nodes[:i], func(other Node) bool { return n.Call == other.Call && n.Port == other.Port }) {
			return errors.New("Rufzeichen auf diesem Port bereits eingetragen")
		}
	}
	return nil
}

func persist(path string, nodes []Node) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".nodes-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err = enc.Encode(nodes); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
