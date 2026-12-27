package clients

import (
	"sync"
	"time"
)

var istZone = mustLoadIST()

func mustLoadIST() *time.Location {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		return time.FixedZone("IST", 5*3600+30*60)
	}
	return loc
}

// dailyCallCounter counts outbound API calls for the current IST calendar day.
type dailyCallCounter struct {
	mu    sync.Mutex
	day   string
	count int
}

func (c *dailyCallCounter) inc(now time.Time) {
	day := now.In(istZone).Format("2006-01-02")
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.day != day {
		c.day = day
		c.count = 0
	}
	c.count++
}

func (c *dailyCallCounter) countOn(date time.Time) int {
	day := date.In(istZone).Format("2006-01-02")
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.day != day {
		return 0
	}
	return c.count
}
