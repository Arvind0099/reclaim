package main

// The automatic cleanup: a Windows scheduled task that runs
// "Reclaim clean --safe". Reclaim reads the task back from Windows instead of
// remembering it, so the app always shows what will really happen.

import (
	"encoding/xml"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const taskName = `Reclaim\Weekly safe cleanup` // the name of the first release: changing it would orphan existing tasks

type Schedule struct {
	On      bool   `json:"on"`
	Every   string `json:"every"` // daily | weekly | monthly
	Day     string `json:"day"`   // weekly: SUN..SAT, monthly: 1..28
	Time    string `json:"time"`  // 15:04
	Exe     string `json:"exe,omitempty"`
	Missing bool   `json:"missing,omitempty"` // the exe the task starts no longer exists
}

var (
	weekDays = []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}
	timeRe   = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

// scheduleArgs returns the schtasks arguments that create the task. Every
// value is checked here: they end up on a command line.
func scheduleArgs(s Schedule, exe string) ([]string, error) {
	if !timeRe.MatchString(s.Time) {
		return nil, errString("choose a time such as 12:00")
	}
	if strings.ContainsAny(exe, `"`) || exe == "" {
		return nil, errString("can't find the path of Reclaim.exe")
	}
	// conhost --headless runs the console exe without flashing a window
	args := []string{"/Create", "/F", "/TN", taskName, "/ST", s.Time, "/TR", `conhost.exe --headless "` + exe + `" clean --safe --quiet --source schedule`}
	switch s.Every {
	case "daily":
		return append(args, "/SC", "DAILY"), nil
	case "weekly":
		for _, d := range weekDays {
			if d == s.Day {
				return append(args, "/SC", "WEEKLY", "/D", d), nil
			}
		}
		return nil, errString("choose a day of the week")
	case "monthly":
		if n, err := strconv.Atoi(s.Day); err == nil && n >= 1 && n <= 28 { // every month has these
			return append(args, "/SC", "MONTHLY", "/D", strconv.Itoa(n)), nil
		}
		return nil, errString("choose a day from 1 to 28")
	}
	return nil, errString("choose daily, weekly or monthly")
}

// parseSchedule reads the XML printed by "schtasks /Query /XML".
func parseSchedule(b []byte) (Schedule, bool) {
	text := string(b)
	if i := strings.Index(text, "?>"); i >= 0 { // it says UTF-16 but isn't when written to a pipe
		text = text[i+2:]
	}
	certain := utf8.ValidString(text) // otherwise the path has letters of an old code page
	text = strings.ToValidUTF8(text, "?")
	var x struct {
		Triggers struct {
			Calendar struct {
				Start string    `xml:"StartBoundary"`
				Day   *struct{} `xml:"ScheduleByDay"`
				Week  *struct {
					Days struct {
						List []struct{ XMLName xml.Name } `xml:",any"`
					} `xml:"DaysOfWeek"`
				} `xml:"ScheduleByWeek"`
				Month *struct {
					Days []string `xml:"DaysOfMonth>Day"`
				} `xml:"ScheduleByMonth"`
			} `xml:"CalendarTrigger"`
		} `xml:"Triggers"`
		Exec struct {
			Command   string
			Arguments string
		} `xml:"Actions>Exec"`
	}
	if xml.Unmarshal([]byte(text), &x) != nil {
		return Schedule{}, false
	}
	s := Schedule{On: true}
	c := x.Triggers.Calendar
	if _, t, ok := strings.Cut(c.Start, "T"); ok && len(t) >= 5 {
		s.Time = t[:5]
	}
	switch {
	case c.Week != nil:
		s.Every = "weekly"
		if l := c.Week.Days.List; len(l) > 0 && len(l[0].XMLName.Local) > 3 {
			s.Day = strings.ToUpper(l[0].XMLName.Local[:3])
		}
	case c.Month != nil:
		s.Every = "monthly"
		if len(c.Month.Days) > 0 {
			s.Day = c.Month.Days[0]
		}
	case c.Day != nil:
		s.Every = "daily"
	}
	if parts := strings.SplitN(x.Exec.Arguments, `"`, 3); len(parts) == 3 {
		s.Exe = parts[1]
		s.Missing = certain && !exists(s.Exe)
	}
	return s, true
}

// scheduler remembers the answer of schtasks for a while: the app asks often.
type scheduler struct {
	mu   sync.Mutex
	last Schedule
	at   time.Time
}

func (x *scheduler) get() Schedule {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.at.IsZero() || time.Since(x.at) > time.Minute {
		x.last, x.at = Schedule{}, time.Now()
		if out, err := hiddenCmd("schtasks", "/Query", "/TN", taskName, "/XML").Output(); err == nil {
			x.last, _ = parseSchedule(out)
			x.last.On = true
		}
	}
	return x.last
}

func (x *scheduler) set(s Schedule) error {
	args := []string{"/Delete", "/F", "/TN", taskName}
	if s.On {
		exe, _ := os.Executable()
		var err error
		if args, err = scheduleArgs(s, exe); err != nil {
			return err
		}
	}
	out, err := hiddenCmd("schtasks", args...).CombinedOutput()
	x.mu.Lock()
	x.at = time.Time{} // ask Windows again
	x.mu.Unlock()
	if err != nil {
		msg := strings.TrimSpace(strings.ToValidUTF8(string(out), "?"))
		if msg == "" {
			msg = err.Error()
		}
		return errString("Task Scheduler: " + msg)
	}
	return nil
}

func (s Schedule) String() string {
	if !s.On {
		return "off"
	}
	return strings.TrimSpace(fmt.Sprintf("%s %s", s.Every, strings.TrimSpace(s.Day+" "+s.Time)))
}
