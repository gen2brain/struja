package struja

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// CPU is the frequency state of one logical CPU, in MHz.
type CPU struct {
	ID       int
	Cur      int
	Min      int
	Max      int
	HWMin    int
	HWMax    int
	Governor string
	EPP      string
}

// Frequency is the cpufreq state of the system.
type Frequency struct {
	Driver    string
	Governors []string
	EPPs      []string
	// Turbo is nil when the driver has no turbo switch.
	Turbo *bool
	CPUs  []CPU
}

// parseCPUList parses a kernel CPU list such as "0-3,5,7-8".
func parseCPUList(s string) []int {
	var out []int
	for part := range strings.SplitSeq(strings.TrimSpace(s), ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		a, err := strconv.Atoi(lo)
		if err != nil {
			continue
		}
		b := a
		if isRange {
			if b, err = strconv.Atoi(hi); err != nil {
				continue
			}
		}
		for i := a; i <= b; i++ {
			out = append(out, i)
		}
	}
	return out
}

func (s Sys) khz(cpu, file string) int {
	v, err := s.readInt("sys/devices/system/cpu", cpu, "cpufreq", file)
	if err != nil {
		return 0
	}
	return v / 1000
}

// Frequency reads the cpufreq state of the online CPUs.
func (s Sys) Frequency() (Frequency, error) {
	online, err := s.read("sys/devices/system/cpu/online")
	if err != nil {
		return Frequency{}, err
	}
	var f Frequency
	for _, id := range parseCPUList(online) {
		name := "cpu" + strconv.Itoa(id)
		c := CPU{
			ID:    id,
			Cur:   s.khz(name, "scaling_cur_freq"),
			Min:   s.khz(name, "scaling_min_freq"),
			Max:   s.khz(name, "scaling_max_freq"),
			HWMin: s.khz(name, "cpuinfo_min_freq"),
			HWMax: s.khz(name, "cpuinfo_max_freq"),
		}
		c.Governor, _ = s.read("sys/devices/system/cpu", name, "cpufreq/scaling_governor")
		c.EPP, _ = s.read("sys/devices/system/cpu", name, "cpufreq/energy_performance_preference")
		f.CPUs = append(f.CPUs, c)
	}
	if len(f.CPUs) > 0 {
		first := "cpu" + strconv.Itoa(f.CPUs[0].ID)
		f.Driver, _ = s.read("sys/devices/system/cpu", first, "cpufreq/scaling_driver")
		if v, err := s.read("sys/devices/system/cpu", first, "cpufreq/scaling_available_governors"); err == nil {
			f.Governors = strings.Fields(v)
		}
		if v, err := s.read("sys/devices/system/cpu", first, "cpufreq/energy_performance_available_preferences"); err == nil {
			f.EPPs = strings.Fields(v)
		}
	}
	if v, err := s.readInt("sys/devices/system/cpu/intel_pstate/no_turbo"); err == nil {
		f.Turbo = new(v == 0)
	} else if v, err := s.readInt("sys/devices/system/cpu/cpufreq/boost"); err == nil {
		f.Turbo = new(v == 1)
	}
	return f, nil
}

// CPUTimes is the time a CPU spent busy and idle, in clock ticks, from /proc/stat.
type CPUTimes struct {
	// ID is -1 for the line of all CPUs together.
	ID   int
	Busy uint64
	Idle uint64
}

// CPUTimes reads /proc/stat; the first entry is the total.
func (s Sys) CPUTimes() ([]CPUTimes, error) {
	f, err := os.Open(s.path("proc/stat"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []CPUTimes
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}
		t := CPUTimes{ID: -1}
		if id := fields[0][3:]; id != "" {
			if t.ID, err = strconv.Atoi(id); err != nil {
				continue
			}
		}
		for i, v := range fields[1:] {
			n, _ := strconv.ParseUint(v, 10, 64)
			switch i {
			case 3, 4:
				t.Idle += n
			case 8, 9:
			default:
				t.Busy += n
			}
		}
		out = append(out, t)
	}
	return out, sc.Err()
}

// Load returns the busy percentage of each CPU between two readings, matched by ID.
func Load(prev, cur []CPUTimes) map[int]float64 {
	before := make(map[int]CPUTimes, len(prev))
	for _, p := range prev {
		before[p.ID] = p
	}
	out := make(map[int]float64, len(cur))
	for _, c := range cur {
		p, ok := before[c.ID]
		if !ok || c.Busy < p.Busy || c.Idle < p.Idle {
			continue
		}
		busy, idle := float64(c.Busy-p.Busy), float64(c.Idle-p.Idle)
		if busy+idle > 0 {
			out[c.ID] = busy / (busy + idle) * 100
		}
	}
	return out
}
