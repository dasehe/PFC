// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/sessions"
)

// A cooling profile is a subprofile of Custom: the fans in groups, each group
// with its own curve or speed. It is made by hand, suggested from what is known
// about the fans, or built from the recordings of a game.

// FanPlan is what a proposed profile does with one fan, in words.
type FanPlan struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Does string `json:"does"`
}

// GroupDraft is a group with the curve it follows, as edited.
type GroupDraft struct {
	config.FanGroup
	Curve *config.CurveConfig `json:"curve,omitempty"`
}

// ProfileDraft is a profile being made or edited.
type ProfileDraft struct {
	ID     string       `json:"id,omitempty"`
	Name   string       `json:"name"`
	Groups []GroupDraft `json:"groups"`
}

// ProfilePlan is a profile proposed for a game.
type ProfilePlan struct {
	ProfileDraft
	Goal string    `json:"goal"`
	Plan []FanPlan `json:"plan"`
}

type goalStyle struct {
	pump, radiatorLow, radiatorMid int
	chassis                        int // when nothing was learnt
	response, hysteresis, up, down float64
}

var styles = map[string]goalStyle{
	"quiet":       {pump: 45, radiatorLow: 40, radiatorMid: 60, chassis: 35, response: 15, hysteresis: 3, up: 10, down: 2},
	"balanced":    {pump: 55, radiatorLow: 40, radiatorMid: 65, chassis: 45, response: 8, hysteresis: 3, up: 15, down: 2},
	"performance": {pump: 75, radiatorLow: 50, radiatorMid: 80, chassis: 65, response: 3, hysteresis: 2, up: 30, down: 3},
}

func slug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	if s := strings.Trim(b.String(), "-"); s != "" {
		return s
	}
	return "profile"
}

// rising makes a curve's temperatures strictly grow and stay under top.
func rising(top float64, points ...config.CurvePoint) []config.CurvePoint {
	for i := range points {
		points[i].TempC = math.Round(points[i].TempC)
		if i > 0 {
			points[i].TempC = max(points[i].TempC, points[i-1].TempC+2)
			points[i].PWM = max(points[i].PWM, points[i-1].PWM)
		}
	}
	for i := len(points) - 1; i >= 0; i-- {
		points[i].TempC = min(points[i].TempC, top-float64(2*(len(points)-1-i)))
	}
	return points
}

// PlanProfile builds a profile for a game from its recordings and what is known
// about each fan.
// With answers given (taste), they decide the goal, the temperatures the curves
// are built around and how fast the fans react.
func (e *Engine) PlanProfile(name, goal string, recordings []sessions.Session, taste ...Taste) (ProfilePlan, error) {
	var asked *Taste
	if len(taste) > 0 {
		if err := taste[0].valid(); err != nil {
			return ProfilePlan{}, err
		}
		asked, goal = &taste[0], noiseGoal[taste[0].Noise]
	}
	style, ok := styles[goal]
	if !ok {
		return ProfilePlan{}, fmt.Errorf("%w: unknown goal %q", config.ErrInvalid, goal)
	}
	var cpu, hot []float64
	for _, s := range recordings {
		for _, x := range s.Samples {
			if v, ok := x.Temps["CPU"]; ok {
				cpu = append(cpu, v)
			}
			if v, ok := x.Temps[sessions.Hottest]; ok {
				hot = append(hot, v)
			}
		}
	}
	if len(hot) < 60 {
		return ProfilePlan{}, fmt.Errorf("%w: record at least a few minutes first", config.ErrInvalid)
	}
	if len(cpu) == 0 {
		cpu = hot
	}
	slices.Sort(cpu)
	slices.Sort(hot)
	at := func(v []float64, p float64) float64 { return v[int(math.Round(p*float64(len(v)-1)))] }
	if asked != nil {
		r := reactions[asked.Reaction]
		style.response, style.hysteresis, style.up, style.down = r.response, r.hysteresis, r.up, r.down
	}
	// Power learnt for the whole case, when PFC tried speeds in a recording.
	learnt := 0
	for _, p := range sessions.Propose(recordings) {
		if p.Goal == goal && p.PredictedC > 0 {
			learnt = p.PowerPct
		}
	}

	e.mu.RLock()
	defer e.mu.RUnlock()
	top := e.cfg.CriticalTempC - 2
	cpuSensor := ""
	if e.lastSnap != nil {
		for _, t := range e.lastSnap.Temps {
			if (t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower") && (cpuSensor == "" || t.Channel == 1) {
				cpuSensor = t.ID
			}
		}
	}
	id := slug(name)
	out := ProfilePlan{ProfileDraft: ProfileDraft{Name: strings.TrimSpace(name)}, Goal: goal, Plan: []FanPlan{}}
	fans := map[string]config.FanAssignment{}
	curves := []config.CurveConfig{}
	added := map[string]bool{}
	curve := func(suffix, title string, sources []config.SensorRef, points []config.CurvePoint) string {
		cid := "cp-" + id + "-" + suffix
		if !added[cid] {
			added[cid] = true
			curves = append(curves, config.CurveConfig{ID: cid, Name: out.Name + " · " + title, CombineMode: "max", Sources: sources, Points: points,
				ResponseS: style.response, HysteresisC: style.hysteresis, RampUpPctPerS: style.up, RampDnPctPerS: style.down})
		}
		return cid
	}
	describe := func(points []config.CurvePoint) string {
		var parts []string
		for _, p := range points {
			parts = append(parts, fmt.Sprintf("%.0f° → %d %%", p.TempC, p.PWM))
		}
		return strings.Join(parts, ", ")
	}
	for _, f := range e.cfg.Fans {
		if !f.Enabled || hostCard(f) {
			continue // a card on the host keeps what it has
		}
		label := f.Name
		if label == "" {
			label = f.ID
		}
		var a config.FanAssignment
		does := ""
		switch {
		case f.Kind == calib.KindPump:
			pct := min(100, max(style.pump, f.MinPWM, calib.PumpFloor))
			a = config.FanAssignment{Mode: "manual", ManualPWM: pct}
			does = fmt.Sprintf("Fixed at %d %%: pumps barely change temperatures, and a steady one is not noticed", pct)
		case f.Kind == calib.KindCPU && cpuSensor != "":
			knee := at(cpu, .9)
			if goal == "quiet" {
				knee += 2
			} else if goal == "performance" {
				knee = at(cpu, .5)
			}
			points := rising(top, pt(knee-5, style.radiatorLow), pt(knee+4, style.radiatorMid), pt(knee+10, 100))
			if asked != nil {
				t := coolingTarget[asked.Cooling]
				points = rising(top, pt(t-12, style.radiatorLow), pt(t-2, style.radiatorMid), pt(t+6, 100))
			}
			a = config.FanAssignment{Mode: "curve", CurveID: curve("radiator", "Radiator", []config.SensorRef{{Source: "host", SensorID: cpuSensor}}, points)}
			does = "Follows the processor: " + describe(points)
		default:
			power, why := style.chassis, ""
			if learnt > 0 {
				power = learnt
				why = " (measured while recording)"
			}
			sources := []config.SensorRef{{Source: config.SourceGuestGPUs}}
			if cpuSensor != "" {
				sources = append([]config.SensorRef{{Source: "host", SensorID: cpuSensor}}, sources...)
			}
			suffix, title := "chassis", "Chassis"
			var points []config.CurvePoint
			if helps, tried := e.cfg.Helps[f.ID]; tried && len(helps) == 0 {
				suffix, title = "quiet-chassis", "Chassis (quiet)"
				points = rising(top, pt(at(hot, .9), 30), pt(top-5, 60), pt(top, 100))
				why = " (Thermal Impact Analysis found it cools nothing measurable)"
			} else {
				mid := 25 + (power-25)/2
				points = rising(top, pt(at(hot, .1)+3, 25), pt(at(hot, .5), max(25, mid)), pt(at(hot, .9)+2, max(30, power)), pt(at(hot, .9)+12, 100))
				if asked != nil {
					t := coolingTarget[asked.Cooling]
					points = rising(top, pt(t-18, 25), pt(t-9, max(25, mid)), pt(t, max(30, power)), pt(t+8, 100))
				}
			}
			a = config.FanAssignment{Mode: "curve", CurveID: curve(suffix, title, sources, points)}
			does = "Follows processor and card: " + describe(points) + why
		}
		// What it means in this game: the speed at the temperature usually seen.
		if i := slices.IndexFunc(curves, func(c config.CurveConfig) bool { return c.ID == a.CurveID }); i >= 0 && len(f.RPMTable) > 0 {
			usual := at(hot, .5)
			if f.Kind == calib.KindCPU {
				usual = at(cpu, .5)
			}
			if rpm := calib.Interpolate(f.RPMTable, max(f.MinPWM, interpolateCurve(curves[i].Points, usual))); rpm > 0 {
				does += fmt.Sprintf(". About %d RPM most of the time (%.0f °C)", rpm, usual)
			}
		}
		fans[f.ID] = a
		out.Plan = append(out.Plan, FanPlan{ID: f.ID, Name: label, Kind: f.Kind, Does: does})
	}
	if len(fans) == 0 {
		return ProfilePlan{}, fmt.Errorf("%w: there is no fan to set", config.ErrInvalid)
	}
	names := map[string]string{"radiator": "CPU / Radiator", "chassis": "Chassis", "quiet-chassis": "Chassis (quiet)"}
	for _, g := range config.GroupByAssignment(e.cfg.Fans, fans) {
		d := GroupDraft{FanGroup: g}
		if i := slices.IndexFunc(curves, func(c config.CurveConfig) bool { return c.ID == g.CurveID }); i >= 0 {
			c := curves[i]
			d.Curve, d.Name, d.AutoSensors = &c, names[strings.TrimPrefix(c.ID, "cp-"+id+"-")], true
		}
		out.Groups = append(out.Groups, d)
	}
	return out, nil
}

// A saved curve is one of the user's own, apart from any group: groups that use
// it change with it.
func savedCurve(c config.CurveConfig) bool { return c.Profile == "" && !strings.HasPrefix(c.ID, "cp-") }

// A card in the host drives its own fan: it takes no part in profiles.
func hostCard(f config.FanConfig) bool { return f.Driver == "nouveau" || f.Driver == "amdgpu" }

func (e *Engine) cpuSensorLocked() string {
	id := ""
	if e.lastSnap != nil {
		for _, t := range e.lastSnap.Temps {
			if (t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower") && (id == "" || t.Channel == 1) {
				id = t.ID
			}
		}
	}
	return id
}

// autoSensorsLocked is what a group listens to: a processor cooler follows the
// processor; anything else moving air also follows the cards.
func (e *Engine) autoSensorsLocked(fans []string) []config.SensorRef {
	cooler := len(fans) > 0
	for _, f := range e.cfg.Fans {
		if slices.Contains(fans, f.ID) && f.Kind != calib.KindCPU && !f.Radiator {
			cooler = false
		}
	}
	var out []config.SensorRef
	cpu := e.cpuSensorLocked()
	if cpu != "" {
		out = append(out, config.SensorRef{Source: "host", SensorID: cpu})
	}
	if !cooler || cpu == "" {
		out = append(out, config.SensorRef{Source: config.SourceGuestGPUs})
	}
	return out
}

// DraftProfile is a starting point: "current" groups what the fans do now,
// "suggested" groups them by what they are and where they are.
func (e *Engine) DraftProfile(from string) (ProfileDraft, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := ProfileDraft{Groups: []GroupDraft{}}
	now := map[string]config.FanAssignment{}
	for _, f := range e.cfg.Fans {
		if f.Enabled && !hostCard(f) {
			now[f.ID] = config.FanAssignment{Mode: f.Mode, CurveID: f.CurveID, ManualPWM: f.ManualPWM}
		}
	}
	switch from {
	case "current":
		for _, g := range config.GroupByAssignment(e.cfg.Fans, now) {
			d := GroupDraft{FanGroup: g}
			if i := slices.IndexFunc(e.cfg.Curves, func(c config.CurveConfig) bool { return c.ID == g.CurveID }); i >= 0 && !savedCurve(e.cfg.Curves[i]) {
				c := e.cfg.Curves[i]
				c.Profile, c.Sources, c.Points = "", slices.Clone(c.Sources), slices.Clone(c.Points)
				d.Curve = &c
			}
			out.Groups = append(out.Groups, d)
		}
	case "suggested":
		names := map[string]string{"front": "Front", "rear": "Rear", "top": "Top", "bottom": "Bottom", "side": "Side panel", "inside": "Inside"}
		for _, f := range e.cfg.Fans {
			if _, ok := now[f.ID]; !ok {
				continue
			}
			name := names[f.Position]
			switch {
			case f.Kind == calib.KindPump:
				name = "AIO pump"
			case f.Kind == calib.KindCPU || f.Radiator:
				name = "CPU / Radiator"
			case name == "":
				name = "Chassis"
			}
			i := slices.IndexFunc(out.Groups, func(g GroupDraft) bool { return g.Name == name })
			if i < 0 {
				g := GroupDraft{FanGroup: config.FanGroup{ID: fmt.Sprintf("g%d", len(out.Groups)+1), Name: name, Mode: "curve", AutoSensors: true}}
				if f.Kind == calib.KindPump {
					g.Mode, g.ManualPWM, g.AutoSensors = "manual", max(styles["balanced"].pump, f.MinPWM, calib.PumpFloor), false
				}
				out.Groups, i = append(out.Groups, g), len(out.Groups)
			}
			out.Groups[i].Fans = append(out.Groups[i].Fans, f.ID)
		}
		s := styles["balanced"]
		for i := range out.Groups {
			g := &out.Groups[i]
			if g.Mode != "curve" {
				continue
			}
			points := []config.CurvePoint{{TempC: 45, PWM: 25}, {TempC: 60, PWM: 40}, {TempC: 70, PWM: 65}, {TempC: 80, PWM: 100}}
			if g.Name == "CPU / Radiator" {
				points = []config.CurvePoint{{TempC: 45, PWM: 35}, {TempC: 65, PWM: 45}, {TempC: 74, PWM: s.radiatorMid}, {TempC: 82, PWM: 100}}
			}
			g.Curve = &config.CurveConfig{CombineMode: "max", Sources: e.autoSensorsLocked(g.Fans), Points: points,
				ResponseS: s.response, HysteresisC: s.hysteresis, RampUpPctPerS: s.up, RampDnPctPerS: s.down}
		}
	default:
		return out, fmt.Errorf("%w: unknown starting point %q", config.ErrInvalid, from)
	}
	return out, nil
}

// ProfileByID returns a saved profile with its curves, to edit it.
func (e *Engine) ProfileByID(id string) (ProfileDraft, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	i := slices.IndexFunc(e.cfg.Profiles, func(x config.CoolingProfile) bool { return x.ID == id })
	if i < 0 {
		return ProfileDraft{}, fmt.Errorf("%w: no such profile", config.ErrInvalid)
	}
	p := e.cfg.Profiles[i]
	out := ProfileDraft{ID: p.ID, Name: p.Name, Groups: []GroupDraft{}}
	for _, g := range p.Groups {
		d := GroupDraft{FanGroup: g}
		d.Fans = slices.Clone(g.Fans)
		if k := slices.IndexFunc(e.cfg.Curves, func(c config.CurveConfig) bool { return c.ID == g.CurveID }); k >= 0 && !savedCurve(e.cfg.Curves[k]) {
			c := e.cfg.Curves[k]
			d.Curve = &c
			// Sensors chosen later in the curve editor are kept.
			d.AutoSensors = d.AutoSensors && slices.Equal(c.Sources, e.autoSensorsLocked(g.Fans))
		}
		out.Groups = append(out.Groups, d)
	}
	return out, nil
}

// SaveProfile stores a profile, replacing the one with its ID or name. Every
// fan must be in one of its groups, and each curve group gets its own curve.
func (e *Engine) SaveProfile(d ProfileDraft) (config.CoolingProfile, error) {
	invalid := func(format string, args ...any) (config.CoolingProfile, error) {
		return config.CoolingProfile{}, fmt.Errorf("%w: "+format, append([]any{config.ErrInvalid}, args...)...)
	}
	name := strings.TrimSpace(config.CleanName(d.Name))
	if name == "" {
		return invalid("the profile needs a name")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	next := *e.cfg
	next.Curves = slices.Clone(e.cfg.Curves)
	next.Profiles = slices.Clone(e.cfg.Profiles)
	named := slices.IndexFunc(next.Profiles, func(x config.CoolingProfile) bool { return strings.EqualFold(x.Name, name) })
	at := slices.IndexFunc(next.Profiles, func(x config.CoolingProfile) bool { return x.ID == d.ID })
	switch {
	case at < 0:
		at = named
	case named >= 0 && named != at:
		return invalid("there is another profile called %q", name)
	}
	p := config.CoolingProfile{ID: "p-" + strconv.FormatInt(time.Now().UnixMilli(), 36), Name: name}
	if at >= 0 {
		p.ID = next.Profiles[at].ID
	}
	grouped := map[string]bool{}
	for _, g := range d.Groups {
		if len(g.Fans) == 0 {
			continue // an empty group regulates nothing
		}
		fg := g.FanGroup
		fg.ID = "g" + strconv.Itoa(len(p.Groups)+1)
		fg.Name = strings.TrimSpace(config.CleanName(fg.Name))
		if fg.Name == "" {
			fg.Name = "Group " + strconv.Itoa(len(p.Groups)+1)
		}
		for _, id := range fg.Fans {
			if !slices.ContainsFunc(next.Fans, func(f config.FanConfig) bool { return f.ID == id }) {
				return invalid("group %q has a fan that does not exist", fg.Name)
			}
			grouped[id] = true
		}
		if fg.Mode == "manual" {
			fg.CurveID, fg.AutoSensors = "", false
		} else if g.Curve == nil && slices.ContainsFunc(next.Curves, func(x config.CurveConfig) bool { return x.ID == fg.CurveID && savedCurve(x) }) {
			fg.AutoSensors = false // the saved curve says what it reads
		} else {
			if g.Curve == nil || len(g.Curve.Points) == 0 {
				return invalid("group %q needs a curve", fg.Name)
			}
			c := *g.Curve
			c.ID, c.Name, c.Profile = "cp-"+p.ID+"-"+fg.ID, name+" · "+fg.Name, ""
			c.Points = slices.Clone(c.Points)
			slices.SortFunc(c.Points, func(a, b config.CurvePoint) int { return cmp.Compare(a.TempC, b.TempC) })
			if c.CombineMode == "" {
				c.CombineMode = "max"
			}
			if fg.AutoSensors || len(c.Sources) == 0 {
				c.Sources, fg.AutoSensors = e.autoSensorsLocked(fg.Fans), true
			}
			fg.CurveID = c.ID
			if i := slices.IndexFunc(next.Curves, func(x config.CurveConfig) bool { return x.ID == c.ID }); i >= 0 {
				next.Curves[i] = c
			} else {
				next.Curves = append(next.Curves, c)
			}
		}
		p.Groups = append(p.Groups, fg)
	}
	for _, f := range next.Fans {
		if f.Enabled && !hostCard(f) && !grouped[f.ID] {
			return invalid("%q is in no group yet", cmp.Or(f.Name, f.ID))
		}
	}
	if at >= 0 {
		next.Profiles[at] = p
	} else {
		next.Profiles = append(next.Profiles, p)
	}
	if err := config.Validate(&next); err != nil {
		return config.CoolingProfile{}, err
	}
	*e.cfg = next
	if e.cfg.Preset == "custom" && e.cfg.ActiveProfile == p.ID {
		e.useProfileLocked(p)
	}
	dropUnusedProfileCurves(e.cfg)
	return p, config.Save(e.cfgPath, e.cfg)
}

// useProfileLocked puts every fan as its group says.
func (e *Engine) useProfileLocked(p config.CoolingProfile) {
	e.cfg.Fans = slices.Clone(e.cfg.Fans)
	for k := range e.cfg.Fans {
		f := &e.cfg.Fans[k]
		for _, g := range p.Groups {
			if slices.Contains(g.Fans, f.ID) {
				f.Mode, f.CurveID, f.ManualPWM = g.Mode, g.CurveID, g.ManualPWM
			}
		}
	}
	// Fans the profile does not speak of must not stay on a behaviour's curve.
	detachProfileCurves(e.cfg)
	e.cfg.Preset, e.cfg.ActiveProfile, e.cfg.Custom = "custom", p.ID, nil
	e.fanState = map[string]*fanRuntimeState{}
}

// ApplyProfile switches to Custom with this profile.
func (e *Engine) ApplyProfile(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	i := slices.IndexFunc(e.cfg.Profiles, func(x config.CoolingProfile) bool { return x.ID == id })
	if i < 0 {
		return fmt.Errorf("%w: no such profile", config.ErrInvalid)
	}
	e.useProfileLocked(e.cfg.Profiles[i])
	return config.Save(e.cfgPath, e.cfg)
}

// Curves made for groups go when nothing follows them any more.
func dropUnusedProfileCurves(c *config.Config) {
	used := map[string]bool{}
	for _, f := range c.Fans {
		used[f.CurveID] = true
	}
	for _, a := range c.Custom {
		used[a.CurveID] = true
	}
	for _, p := range c.Profiles {
		for _, g := range p.Groups {
			used[g.CurveID] = true
		}
	}
	for _, g := range c.GPUControls {
		used[g.CurveID] = true
	}
	c.Curves = slices.DeleteFunc(slices.Clone(c.Curves), func(cu config.CurveConfig) bool { return strings.HasPrefix(cu.ID, "cp-") && !used[cu.ID] })
}

// DeleteProfile removes a saved profile. Its fans keep what they do now.
func (e *Engine) DeleteProfile(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := len(e.cfg.Profiles)
	e.cfg.Profiles = slices.DeleteFunc(slices.Clone(e.cfg.Profiles), func(x config.CoolingProfile) bool { return x.ID == id })
	if len(e.cfg.Profiles) == n {
		return fmt.Errorf("%w: no such profile", config.ErrInvalid)
	}
	if e.cfg.ActiveProfile == id {
		e.cfg.ActiveProfile = ""
	}
	dropUnusedProfileCurves(e.cfg)
	return config.Save(e.cfgPath, e.cfg)
}

// followActiveProfile keeps the profile in use true to its fans when something
// else (the API) changes one: a group whose fans no longer agree is split.
func followActiveProfile(c *config.Config) {
	if c.Preset != "custom" {
		return
	}
	how := map[string]config.FanAssignment{}
	for _, f := range c.Fans {
		how[f.ID] = config.FanAssignment{Mode: cmp.Or(f.Mode, "curve"), CurveID: f.CurveID, ManualPWM: f.ManualPWM}
	}
	same := func(g config.FanGroup, a config.FanAssignment) bool {
		return g.Mode == a.Mode && (g.Mode == "manual" && g.ManualPWM == a.ManualPWM || g.Mode == "curve" && g.CurveID == a.CurveID)
	}
	c.Profiles = slices.Clone(c.Profiles)
	for i := range c.Profiles {
		if c.Profiles[i].ID != c.ActiveProfile {
			continue
		}
		var groups []config.FanGroup
		for _, g := range c.Profiles[i].Groups {
			var parts []config.FanGroup
			for _, id := range g.Fans {
				a, ok := how[id]
				if !ok {
					continue // the fan was removed
				}
				k := slices.IndexFunc(parts, func(p config.FanGroup) bool { return same(p, a) })
				if k < 0 {
					part := g
					part.Fans, part.Mode, part.ManualPWM, part.CurveID = nil, a.Mode, a.ManualPWM, a.CurveID
					if a.Mode == "manual" {
						part.CurveID = ""
					}
					if len(parts) > 0 {
						part.ID, part.Name = g.ID+"-"+strconv.Itoa(len(parts)+1), g.Name+" "+strconv.Itoa(len(parts)+1)
					}
					parts, k = append(parts, part), len(parts)
				}
				parts[k].Fans = append(parts[k].Fans, id)
			}
			groups = append(groups, parts...)
		}
		c.Profiles[i].Groups = groups
	}
}
