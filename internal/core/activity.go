package core

import "time"

// Activity counts application frames, not carrier detection or RF power.
// The ring stays accurate even if a burst evicts the entire terminal log.
type Activity struct {
	Second int64 `json:"second"`
	RX     int   `json:"rx"`
	TX     int   `json:"tx"`
}

func (c *Core) count(at time.Time, kind string) {
	second := at.Unix()
	bucket := &c.status.Activity[second%60]
	if bucket.Second != second {
		*bucket = Activity{Second: second}
	}
	switch kind {
	case "rx", "monitor", "ui", "control", "invalid":
		c.status.RX++
		bucket.RX++
	case "tx":
		c.status.TX++
		bucket.TX++
	}
}
