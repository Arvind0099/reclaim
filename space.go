package main

// Free-space history: one measurement per drive and day, so the Overview can
// show where a drive is heading.

import (
	"sync"
	"time"
)

type SpacePoint struct {
	Day   string `json:"d"` // 2006-01-02
	Free  uint64 `json:"free"`
	Total uint64 `json:"total"`
}

const (
	spaceFile = "space.json"
	spaceDays = 400 // kept per drive
)

var spaceMu sync.Mutex

// recordSpace stores today's free space of every drive (the last one wins).
func recordSpace() {
	addSpace(time.Now().Format("2006-01-02"), listDrives())
}

func addSpace(day string, drives []Drive) {
	spaceMu.Lock()
	defer spaceMu.Unlock()
	h := map[string][]SpacePoint{}
	readData(spaceFile, &h)
	for _, d := range drives {
		list := h[d.Letter]
		if n := len(list); n > 0 && list[n-1].Day == day {
			list = list[:n-1]
		}
		list = append(list, SpacePoint{Day: day, Free: d.Free, Total: d.Total})
		h[d.Letter] = list[max(0, len(list)-spaceDays):]
	}
	writeData(spaceFile, h)
}

func spaceTrend() map[string][]SpacePoint {
	spaceMu.Lock()
	defer spaceMu.Unlock()
	h := map[string][]SpacePoint{}
	readData(spaceFile, &h)
	return h
}
