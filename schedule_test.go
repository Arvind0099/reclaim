package main

// The scheduler is tested without creating a task: only the arguments and the
// parser.

import (
	"os"
	"strings"
	"testing"
)

func TestScheduleArgs(t *testing.T) {
	exe := `C:\My Apps\Reclaim.exe`
	for _, c := range []struct {
		s    Schedule
		want string // "" = refused
	}{
		{Schedule{Every: "daily", Time: "03:30"}, "/SC DAILY"},
		{Schedule{Every: "weekly", Day: "SUN", Time: "12:00"}, "/SC WEEKLY /D SUN"},
		{Schedule{Every: "monthly", Day: "28", Time: "23:59"}, "/SC MONTHLY /D 28"},
		{Schedule{Every: "weekly", Day: "FUNDAY", Time: "12:00"}, ""},
		{Schedule{Every: "weekly", Time: "12:00"}, ""},
		{Schedule{Every: "monthly", Day: "31", Time: "12:00"}, ""},
		{Schedule{Every: "monthly", Day: "1 /RU SYSTEM", Time: "12:00"}, ""},
		{Schedule{Every: "hourly", Time: "12:00"}, ""},
		{Schedule{Every: "daily", Time: "24:00"}, ""},
		{Schedule{Every: "daily", Time: "12:00\n"}, ""},
		{Schedule{Every: "daily", Time: ""}, ""},
	} {
		args, err := scheduleArgs(c.s, exe)
		if c.want == "" {
			if err == nil {
				t.Errorf("%+v should be refused, got %q", c.s, args)
			}
			continue
		}
		line := strings.Join(args, " ")
		if err != nil || !strings.Contains(line, c.want) || !strings.Contains(line, `"C:\My Apps\Reclaim.exe" clean --safe --quiet`) || !strings.Contains(line, "/ST "+c.s.Time) {
			t.Errorf("%+v: %v %q", c.s, err, line)
		}
	}
	if _, err := scheduleArgs(Schedule{Every: "daily", Time: "12:00"}, `C:\a" /RU "b`); err == nil {
		t.Error("a quote in the path should be refused")
	}
}

func TestParseSchedule(t *testing.T) {
	exe, _ := os.Executable()
	doc := func(when, args string) []byte {
		return []byte("<?xml version=\"1.0\" encoding=\"UTF-16\"?>\r\r\n<Task version=\"1.2\" xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\">\r\r\n" +
			"<Triggers><CalendarTrigger><StartBoundary>2026-01-04T09:15:00</StartBoundary>" + when + "</CalendarTrigger></Triggers>" +
			"<Actions Context=\"Author\"><Exec><Command>conhost.exe</Command><Arguments>" + args + "</Arguments></Exec></Actions></Task>")
	}
	good := `--headless "` + exe + `" clean --safe --quiet --source schedule`
	for _, c := range []struct{ when, every, day string }{
		{"<ScheduleByWeek><WeeksInterval>1</WeeksInterval><DaysOfWeek><Wednesday /></DaysOfWeek></ScheduleByWeek>", "weekly", "WED"},
		{"<ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay>", "daily", ""},
		{"<ScheduleByMonth><Months><January /></Months><DaysOfMonth><Day>15</Day></DaysOfMonth></ScheduleByMonth>", "monthly", "15"},
	} {
		s, ok := parseSchedule(doc(c.when, good))
		if !ok || !s.On || s.Every != c.every || s.Day != c.day || s.Time != "09:15" || s.Missing || !strings.EqualFold(s.Exe, exe) {
			t.Errorf("%s: %v %+v", c.every, ok, s)
		}
	}
	if s, _ := parseSchedule(doc("", `--headless "C:\gone\Reclaim.exe" clean`)); !s.Missing {
		t.Error("a moved exe should be noticed")
	}
	// the path has letters of an old code page: it can't be checked, so no false alarm
	if s, ok := parseSchedule(doc("", "--headless \"C:\\B\x81cher\\Reclaim.exe\" clean")); !ok || s.Missing {
		t.Errorf("unreadable path: %v %+v", ok, s)
	}
	if _, ok := parseSchedule([]byte("not xml")); ok {
		t.Error("rubbish should not parse")
	}
}
