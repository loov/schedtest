package schedtest

import (
	"flag"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

var replayFlag = flag.String("schedtest.replay", "", "run one schedule, e.g. 0,1.2,@1s")

// Schedule encodes a path for Options.Schedule or -schedtest.replay.
func Schedule(path []Choice) string {
	fields := make([]string, len(path))
	for j, c := range path {
		fields[j] = strconv.Itoa(c.Actor)
		if c.Actor < 0 {
			fields[j] = "@" + c.Delay.String()
		} else if c.Variant != 0 {
			fields[j] += "." + strconv.Itoa(c.Variant)
		}
	}
	return strings.Join(fields, ",")
}

func parseSchedule(raw string) ([]Choice, error) {
	if raw == "" {
		raw = *replayFlag
	}
	if raw == "" {
		return nil, nil
	}
	var path []Choice
	for field := range strings.SplitSeq(raw, ",") {
		if s, ok := strings.CutPrefix(field, "@"); ok {
			if d, err := time.ParseDuration(s); err == nil && d > 0 {
				path = append(path, Choice{Actor: -1, Delay: d})
				continue
			}
		} else {
			a, v, ok := strings.Cut(field, ".")
			if !ok {
				v = "0"
			}
			id, e := strconv.Atoi(a)
			n, err := strconv.Atoi(v)
			if e == nil && err == nil && id >= 0 && n >= 0 {
				path = append(path, Choice{Actor: id, Variant: n})
				continue
			}
		}
		return nil, fmt.Errorf("schedtest: invalid schedule item %q", field)
	}
	return path, nil
}

func unavailable(j int, c Choice) error {
	return fmt.Errorf("schedule step %d unavailable: %s", j+1, Schedule([]Choice{c}))
}

// Failure records a path ending in a violation, panic or search error.
// Path is the original trace. Shorter, when present, reproduces the error.
type Failure struct {
	requested     []Choice
	Run           int
	Cause         error
	Path, Shorter []Choice
	Details       string
}

func (f *Failure) Unwrap() error { return f.Cause }

func (f *Failure) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "schedtest: path %d: %v\nsteps: ", f.Run, f.Cause)
	for i, c := range f.Path {
		if i != 0 {
			b.WriteString(", ")
		}
		b.WriteString(c.String())
	}
	path := f.Path
	if f.requested != nil {
		path = f.requested
	}
	if f.Shorter != nil {
		path = f.Shorter
		fmt.Fprintf(&b, "\nreduced from %d to %d steps", len(f.Path), len(path))
	}
	b.WriteString(f.Details)
	if len(path) > 0 {
		fmt.Fprintf(&b, "\nreplay: -schedtest.replay=%s", Schedule(path))
	}
	return b.String()
}

// follow replays a candidate without pruning. Resolve labels and check
// availability again because removing a step can change the next choice.
func (m Machine[S]) follow(route []Choice, stats *Stats, path *[]Choice, details *strings.Builder) (err error) {
	defer catchPanic(&err)
	s := m.Initial
	for j, c := range route {
		if c.Actor < 0 {
			if m.Delay == nil || m.Delay(s) != c.Delay {
				return unavailable(j, c)
			}
		} else {
			if c.Actor >= m.Actors {
				return unavailable(j, c)
			}
			label, n := m.Offer(s, c.Actor)
			if c.Variant >= n {
				return unavailable(j, c)
			}
			c.Label = label
		}
		if details != nil {
			where := "clock"
			if c.Actor >= 0 {
				where = m.Site(s, c.Actor)
			}
			fmt.Fprintf(details, "\n  %d. %s %s", j+1, c, where)
		}
		*path = append(*path, c)
		stats.Steps++
		next := m.Resume(s, c)
		if details != nil {
			changes(details, "", reflect.ValueOf(s), reflect.ValueOf(next))
		}
		s = next
		if m.Check != nil {
			if err := m.Check(s); err != nil {
				return err
			}
		}
	}
	if m.Terminal != nil {
		for i := range m.Actors {
			if _, n := m.Offer(s, i); n != 0 {
				return nil
			}
		}
		if m.Delay == nil || m.Delay(s) <= 0 {
			return m.Terminal(s)
		}
	}
	return nil
}

func changes(b *strings.Builder, name string, a, z reflect.Value) {
	if a.Equal(z) {
		return
	}
	switch a.Kind() {
	case reflect.Struct:
		for i := range a.NumField() {
			field := a.Type().Field(i).Name
			if name != "" {
				field = name + "." + field
			}
			changes(b, field, a.Field(i), z.Field(i))
		}
	case reflect.Array:
		for i := range a.Len() {
			changes(b, fmt.Sprintf("%s[%d]", name, i), a.Index(i), z.Index(i))
		}
	default:
		fmt.Fprintf(b, " %s=%v→%v", name, a, z)
	}
}

// Diagnose only machines with source information. Keep user callbacks
// on ordinary machines single-shot. Bound retries on long counterexamples.
func (m Machine[S]) diagnose(f *Failure, shrink bool) {
	if m.Site == nil || len(f.Path) == 0 {
		return
	}
	path := f.Path
	switch f.Cause.(type) {
	case Violation, Deadlock:
		if shrink {
			budget := 256
			for size := len(path) / 2; size > 0 && budget > 0; size /= 2 {
				for j := 0; j+size <= len(path) && budget > 0; {
					budget--
					candidate := slices.Delete(slices.Clone(path), j, j+size)
					var actual []Choice
					err := m.follow(candidate, new(Stats), &actual, nil)
					if err != nil && reflect.TypeOf(err) == reflect.TypeOf(f.Cause) && err.Error() == f.Cause.Error() && len(actual) < len(path) {
						path = actual
						f.Shorter = actual
					} else {
						j += size
					}
				}
			}
		}
	}
	var b strings.Builder
	m.follow(path, new(Stats), new([]Choice), &b)
	f.Details = b.String()
}

// Location renders the selected frame before a step, including unchanged
// locals. Generated plans call it only when explaining a failure.
func Location(site string, frame any) string { return fmt.Sprintf("%s %+v", site, frame) }
