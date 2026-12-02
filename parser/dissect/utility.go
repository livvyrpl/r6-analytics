package dissect

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

// Utility and openings, for the 2D replay.
//
// Every bolt, launcher shot, pellet, fire and smoke is an object of its own with a creation record (see kinds in
// buildTracks). Which object is which was matched to the operators carrying them over 187 pro rounds (an operator's
// objects only come up in rounds with that operator).
//
// What opens a wall is in the state records of the wall itself: marker 60 73 85 FE with flags 20 (a reinforcement,
// barricade...) or 40 (a map panel, whose id has 5 bytes), a count, and per hole: where on the panel, who or what
// made it (a player's body or the charge itself) and what it was made with (a game id).

// Util is a thing used: where it was thrown or shot from, when and where it ended up, and until when it lasted.
type Util struct {
	What      string  `json:"what"`
	Owner     string  `json:"owner,omitempty"`
	TeamIndex int     `json:"teamIndex"`
	T0        float32 `json:"t0"` // when it left the hand, or showed up
	T         float32 `json:"t"`  // when it landed
	End       float32 `json:"end,omitempty"`
	SX        float32 `json:"sx"`
	SY        float32 `json:"sy"`
	X         float32 `json:"x"`
	Y         float32 `json:"y"`
	Z         float32 `json:"z"`
	N         int     `json:"n,omitempty"`
	Area      bool    `json:"area,omitempty"`
}

// Opening is a wall, hatch or floor opened with a charge, gadget or explosive.
type Opening struct {
	What      string  `json:"what"`
	Owner     string  `json:"owner,omitempty"`
	TeamIndex int     `json:"teamIndex"`
	T         float32 `json:"t"`
	End       float32 `json:"end"`
	X         float32 `json:"x"`
	Y         float32 `json:"y"`
	Z         float32 `json:"z"`
	Angle     float32 `json:"a,omitempty"`
	Hard      bool    `json:"hard,omitempty"` // reinforced
	Hatch     bool    `json:"hatch,omitempty"`
	N         int     `json:"n"`
}

type utilKind struct {
	what, op string
	area     bool
}

var utilKinds = map[[3]uint32]utilKind{
	{110, 0xC91A9F16, 0x5B38}:     {"Fire Bolt", "CAPITAO", false},
	{110, 0xC9219E16, 0x5B38}:     {"Smoke Bolt", "CAPITAO", false},
	{122, 0x543D, 0}:              {"Fire", "", true},
	{110, 0xC98A5316, 0x5B38}:     {"Incendiary Shot", "TACHANKA", false},
	{122, 0x5416, 0}:              {"Gas", "SMOKE", true},
	{122, 0x4F0F, 0}:              {"Volcán Fire", "GOYO", true},
	{122, 0x59A6, 0}:              {"Kawan Swarm", "GRIM", true},
	{114, 0xF69084B2, 0xBD7FC116}: {"Kawan Hive", "GRIM", false},
	{114, 0xF69084B2, 0xC96BB116}: {"X-KAIROS Pellets", "HIBANA", false},
	{114, 0xF69084B2, 0xD30BBC16}: {"Airjab", "NOMAD", false},
	{114, 0xF69084B2, 0xEDC33516}: {"LV Lance", "KALI", false},
	{110, 0x532D7516, 0x4897}:     {"Impact Launcher", "ZOFIA", false},
	{110, 0xEDB0E316, 0x5B52}:     {"Concussion Launcher", "ZOFIA", false},
	{110, 0xC8BCAF16, 0x5B38}:     {"Breaching Round", "ASH", false},
	{110, 0xEDBB2D16, 0x5B52}:     {"GONNE-6", "", false},
	{130, 0xF69084B2, 0x390A2E16}: {"Candela", "YING", false},
	{126, 0x77EAA516, 0x5803}:     {"Cluster Grenades", "FUZE", false},
	{126, 0xFB7BA8B2, 0x5C50}:     {"Trax Stingers", "GRIDLOCK", true},
	{126, 0x38278D9A, 0x57E0}:     {"R.O.U. Screen", "SENS", true},
	{90, 0x6578, 0}:               {"EMP Grenade", "THATCHER", false},
	{126, 0x11B12D16, 0x560C}:     {"Sonic Burst", "ECHO", false},
	{122, 0x5B3D, 0}:              {"Fear Gas", "FENRIR", true},
	{114, 0xF69084B2, 0xC9822016}: {"Pest", "MOZZIE", false},
	{122, 0x133B5172, 0xF69084B2}: {"Argus Camera", "ZERO", false},
	{114, 0xF69084B2, 0x25EB6416}: {"Noor Gadget", "NOOR", false},
	{110, 0x392A4E16, 0x60DC}:     {"D.O.M. Launcher", "RAUORA", false},
	{126, 0x77EAA916, 0x5803}:     {"Candela Flash", "YING", false},
	{122, 0x5766, 0}:              {"Gu Mine", "LESION", false},
}

// what made a hole, by its game id
var openCause = map[uint64]string{
	0x94688197c: "Exothermic Charge", 0x7f1a5c26a: "Exothermic Charge",
	0x9be7c7be6: "X-KAIROS", 0x38fd1cf6ee: "S.E.L.M.A.", 0x3f319e32b8: "S.E.L.M.A.",
	0x42751fb110: "Hard Breach Charge", 0x7f1a5c257: "Breach Charge", 0x946880d44: "Breach Charge",
	0x27efaf08c0: "Breaching Torch", 0x2418efe317: "Breaching Torch", 0x1ffe78791b: "Breaching Torch",
	0x5c9f2f26cd: "BU-GI Autobreacher", 0x8d34ebcbe: "Cluster Charge", 0x7f1a5c267: "Cluster Charge",
	0x7f1a5c260: "Breaching Round", 0x108f84dcb1: "Impact Launcher", 0x4a46d19692: "GONNE-6",
	0x7f1a5c256: "Nitro Cell", 0xa75ac52fe: "Impact Grenade", 0x7f1a5c26e: "Frag Grenade",
	0x543d851aba: "Volcán Canister", 0x577355c4d7: "Razorbloom Shell",
}

// hits that open soft walls by hand, for the breaches
var hitCause = map[uint64]string{
	0x309b7854fb: "Melee", 0x7f1a5c282: "Melee", 0x7f1a5c286: "Hammer",
	0x92b315eb2: "Shotgun", 0x92b31727d: "Shotgun", 0x92b315ea4: "Shotgun", 0x92b315ea9: "Shotgun", 0x92b31727b: "Shotgun", 0x92b315e96: "Shotgun",
	0x92b315eb1: "Skeleton Key", 0x92b31727c: "Skeleton Key", 0x92b315ea0: "Skeleton Key", 0xa4c4f934c: "Skeleton Key",
}

// what opens a reinforcement (frags and the like only mark it)
var hardCause = map[string]bool{"Exothermic Charge": true, "X-KAIROS": true, "S.E.L.M.A.": true, "Hard Breach Charge": true, "Breaching Torch": true}

// the operator an opening's charge belongs to
var chargeOp = map[string]string{"S.E.L.M.A.": "ACE", "Exothermic Charge": "THERMITE", "BU-GI Autobreacher": "RAM", "Breaching Round": "ASH", "Impact Launcher": "ZOFIA", "RCE-Ratero Charge": "FLORES", "Cluster Charge": "FUZE", "Volcán Canister": "GOYO", "Razorbloom Shell": "THORN"}

type panelHit struct {
	t     float32
	panel uint64
	owner uint32
	cause uint64
}

type utilPt struct{ t, x, y, z float32 }

func f32at(b []byte, o int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b[o:])) }

func (r *Reader) buildUtility(b []byte, frames []frameRef, runOf []int, posRun int, elapsed func(uint32) float32, kinds map[uint32]spawnKind, gone map[uint32]float32, placed map[uint32]Fixture, onPanel map[uint32]bool, bodyOf map[uint32]string) {
	tracks := r.Tracks
	team := map[string]int{}
	opOf := map[string]string{}
	for _, p := range r.Header.Players {
		team[p.Username] = p.TeamIndex
		opOf[p.Username] = operatorKey(p.Operator.String())
	}
	teamOf := func(u string) int {
		if t, ok := team[u]; ok {
			return t
		}
		return -1
	}
	where := func(u string, t float32) (TrackPoint, bool) {
		for _, tr := range tracks {
			if tr.Username != u || len(tr.Points) == 0 {
				continue
			}
			i := sort.Search(len(tr.Points), func(i int) bool { return tr.Points[i].T > t })
			if i > 0 {
				i--
			}
			return tr.Points[i], true
		}
		return TrackPoint{}, false
	}
	pts := map[uint32][]utilPt{}
	want := func(k spawnKind) bool {
		switch k.n {
		case 90, 110, 114, 122, 126, 142, 146, 158:
			return true
		case 130:
			return k.b == 0x9CE245B2 || k.b == 0x390A2E16
		}
		return false
	}
	var hits []panelHit
	for fi, fr := range frames {
		if runOf[fi] != posRun {
			continue
		}
		for i := fr.start + 8; i < fr.end; {
			k := bytes.Index(b[i:fr.end], positionMarker)
			if k < 0 {
				break
			}
			m := i + k
			i = m + 4
			if m-12 < 0 || m+18 > len(b) {
				continue
			}
			id8 := binary.LittleEndian.Uint64(b[m-12:])
			id := uint32(id8)
			fl := b[m+4]
			if fl&0x80 != 0 && id8>>32 == 0 && b[m+5] <= 8 {
				if kd, ok := kinds[id]; ok && want(kd) {
					x, y, z := f32at(b, m+6), f32at(b, m+10), f32at(b, m+14)
					ax, ay := math.Abs(float64(x)), math.Abs(float64(y))
					// next to nothing: relative to whatever it stuck to, not a place on the map
					if x == x && y == y && z == z && ax < 500 && ay < 500 && math.Abs(float64(z)) < 100 && !(ax < 3 && ay < 3 && math.Abs(float64(z)) < 3) && (ax > 0.02 || ay > 0.02) {
						pts[id] = append(pts[id], utilPt{elapsed(fr.num), x, y, z})
					}
				}
			}
			// holes: flags 20 on an object, 40 on a map panel
			if !(fl == 0x20 && id8>>32 == 0) && !(fl == 0x40 && id8>>32 != 0 && id8>>32 < 0x100) {
				continue
			}
			n := int(binary.LittleEndian.Uint32(b[m-4:]))
			end := m + n
			if n < 100 || n > 60000 || end > len(b) {
				continue
			}
			c := int(binary.LittleEndian.Uint32(b[m+5:]))
			if c < 1 || c > 200 {
				continue
			}
			p := m + 9
			t := elapsed(fr.num)
			for j := 0; j < c && p+109 <= end; j++ {
				cause := binary.LittleEndian.Uint64(b[p+49:])
				ow := binary.LittleEndian.Uint32(b[p+33:])
				cnt := int(binary.LittleEndian.Uint32(b[p+105:]))
				if cnt < 0 || cnt > 500 {
					break
				}
				hits = append(hits, panelHit{t, id8, ow, cause})
				p += 109 + 40*cnt
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].t < hits[j].t })

	// things used
	r.Utility = make([]Util, 0, 32)
	for id, ps := range pts {
		kd := kinds[id]
		uk, ok := utilKinds[[3]uint32{kd.n, kd.a, kd.b}]
		if !ok {
			continue
		}
		last := ps[len(ps)-1]
		rest := last.t
		for j := len(ps) - 1; j >= 0; j-- {
			if math.Hypot(float64(ps[j].x-last.x), float64(ps[j].y-last.y))+math.Abs(float64(ps[j].z-last.z)) > 0.4 {
				break
			}
			rest = ps[j].t
		}
		u := Util{What: uk.what, TeamIndex: -1, T0: ps[0].t, T: rest, SX: ps[0].x, SY: ps[0].y, X: last.x, Y: last.y, Z: last.z, Area: uk.area, N: 1}
		if e, ok := gone[id]; ok && e >= rest {
			u.End = e
		}
		// its operator's player; when nobody is on that operator (or it is anyone's), whoever it came from
		own := func(byOp bool) {
			best := math.Inf(1)
			if !byOp {
				best = 5
			}
			for _, tr := range tracks {
				if byOp && opOf[tr.Username] != uk.op {
					continue
				}
				q, ok := where(tr.Username, ps[0].t)
				if !ok {
					continue
				}
				if d := math.Hypot(float64(q.X-ps[0].x), float64(q.Y-ps[0].y)) + math.Abs(float64(q.Z-ps[0].z)); d < best {
					best, u.Owner, u.TeamIndex = d, tr.Username, teamOf(tr.Username)
				}
			}
		}
		if uk.op != "" {
			own(true)
		}
		if u.Owner == "" && !uk.area {
			own(false)
		}
		r.Utility = append(r.Utility, u)
	}
	sort.SliceStable(r.Utility, func(i, j int) bool {
		a, c := r.Utility[i], r.Utility[j]
		if a.T0 != c.T0 {
			return a.T0 < c.T0
		}
		if a.X != c.X {
			return a.X < c.X
		}
		return a.Y < c.Y
	})
	// a fire belongs to whoever shot the bolt or shell that landed there
	for i := range r.Utility {
		f := &r.Utility[i]
		if f.What != "Fire" {
			continue
		}
		best := 4.0
		for _, u := range r.Utility {
			if u.What != "Fire Bolt" && u.What != "Incendiary Shot" {
				continue
			}
			if d := math.Hypot(float64(u.X-f.X), float64(u.Y-f.Y)) + math.Abs(float64(u.Z-f.Z)) + math.Abs(float64(f.T0-u.T)); d < best {
				best, f.Owner, f.TeamIndex = d, u.Owner, u.TeamIndex
			}
		}
	}
	// pellets fired together are one
	out := make([]Util, 0, len(r.Utility))
	for _, u := range r.Utility {
		joined := false
		if u.What == "X-KAIROS Pellets" || u.What == "Cluster Grenades" {
			gap := float32(0.25)
			if u.What == "Cluster Grenades" {
				gap = 4
			}
			for j := len(out) - 1; j >= 0 && out[j].T0 > u.T0-5; j-- {
				o := &out[j]
				if o.What != u.What || o.Owner != u.Owner || u.T0-o.T0 > gap || math.Hypot(float64(o.X-u.X), float64(o.Y-u.Y)) > 4 {
					continue
				}
				n := float32(o.N)
				o.X, o.Y, o.Z = (o.X*n+u.X)/(n+1), (o.Y*n+u.Y)/(n+1), (o.Z*n+u.Z)/(n+1)
				o.N++
				if u.End > 0 && (o.End == 0 || u.End < o.End) {
					o.End = u.End
				}
				joined = true
				break
			}
		}
		if !joined {
			out = append(out, u)
		}
	}
	r.Utility = out

	// openings
	isHard := func(panel uint64) (Fixture, bool) {
		if panel>>32 != 0 {
			return Fixture{}, false
		}
		id := uint32(panel)
		kd, ok := kinds[id]
		if !ok || kd.n != 130 || !onPanel[id] {
			return Fixture{}, false
		}
		hatch := kd.b>>8 == 0x09105A
		if !hatch && kd.b>>24 != 0x70 {
			return Fixture{}, false
		}
		f, ok := placed[id]
		f.Hatch = hatch
		return f, ok
	}
	type hk struct {
		panel uint64
		owner uint32
		cause uint64
		n     int
	}
	seen := map[hk]bool{}
	ops := make([]Opening, 0, 8)
	for i := 0; i < len(hits); {
		j := i
		cnt := map[hk]int{}
		for ; j < len(hits) && hits[j].t == hits[i].t; j++ {
			h := hits[j]
			// a panel sends its older holes again with a new one: only the first time counts
			k := hk{h.panel, h.owner, h.cause, 0}
			cnt[k]++
			k.n = cnt[k]
			if seen[k] {
				continue
			}
			seen[k] = true
			what, ok := openCause[h.cause]
			if !ok {
				continue
			}
			f, hard := isHard(h.panel)
			if hard && !hardCause[what] {
				continue
			}
			if !hard && h.panel>>32 == 0 {
				continue // a barricade
			}
			o := Opening{What: what, T: h.t, End: h.t, TeamIndex: -1, Hard: hard, N: 1}
			have := false
			name, body := bodyOf[h.owner]
			if body {
				o.Owner, o.TeamIndex = name, teamOf(name)
			} else if kd, ok := kinds[h.owner]; ok {
				if what == "Nitro Cell" && kd.n == 158 {
					o.What = "RCE-Ratero Charge"
				}
				ps := pts[h.owner]
				for q := len(ps) - 1; q >= 0; q-- {
					if ps[q].t <= h.t+0.1 {
						o.X, o.Y, o.Z, have = ps[q].x, ps[q].y, ps[q].z, true
						break
					}
				}
				o.Owner, o.TeamIndex = r.chargeOwner(kd, ps, o.What, opOf, where, teamOf)
			}
			switch {
			case hard:
				o.X, o.Y, o.Z, o.Angle, o.Hatch, have = f.X, f.Y, f.Z, f.Angle, f.Hatch, true
			case body && what == "X-KAIROS":
				for _, u := range r.Utility {
					if u.What == "X-KAIROS Pellets" && u.Owner == name && u.End > 0 && math.Abs(float64(u.End-h.t)) < 0.6 {
						o.X, o.Y, o.Z, have = u.X, u.Y, u.Z, true
					}
				}
			case body && what == "Breaching Torch":
				if q, ok := where(name, h.t); ok && q.Yaw == q.Yaw {
					a := float64(q.Yaw) * math.Pi / 180
					o.X, o.Y, o.Z, have = q.X+float32(0.8*math.Cos(a)), q.Y+float32(0.8*math.Sin(a)), q.Z, true
				}
			}
			if have {
				ops = append(ops, o)
			}
		}
		i = j
	}
	// the same charge on one spot is one opening
	op2 := make([]Opening, 0, len(ops))
	for _, o := range ops {
		in := -1
		for j, p := range op2 {
			if p.What == o.What && p.Owner == o.Owner && p.Hard == o.Hard && p.Hatch == o.Hatch && o.T-p.End < 12 && math.Hypot(float64(p.X-o.X), float64(p.Y-o.Y)) < 1.6 && math.Abs(float64(p.Z-o.Z)) < 2.2 {
				in = j
				break
			}
		}
		if in < 0 {
			op2 = append(op2, o)
			continue
		}
		op2[in].End = o.T
		op2[in].N++
	}
	// a reinforced wall opened together with the map panels around it is said once
	r.Openings = make([]Opening, 0, len(op2))
	for _, o := range op2 {
		dup := false
		if !o.Hard {
			for _, p := range op2 {
				if p.Hard && p.What == o.What && p.Owner == o.Owner && math.Abs(float64(p.T-o.T)) < 6 && math.Hypot(float64(p.X-o.X), float64(p.Y-o.Y)) < 3 && math.Abs(float64(p.Z-o.Z)) < 4 {
					dup = true
				}
			}
		}
		if !dup {
			r.Openings = append(r.Openings, o)
		}
	}
	for i := range r.Reinforced {
		f := &r.Reinforced[i]
		for _, o := range r.Openings {
			if o.Hard && o.X == f.X && o.Y == f.Y && o.Z == f.Z && o.T >= f.T && (f.Open == 0 || o.T < f.Open) {
				f.Open, f.OpenBy = o.T, o.What
			}
		}
	}
	// what each melee or shotgun opening was made with, and by whom
	byOwner := map[string][]panelHit{}
	for _, h := range hits {
		if u, ok := bodyOf[h.owner]; ok && hitCause[h.cause] != "" {
			byOwner[u] = append(byOwner[u], h)
		}
	}
	for i := range r.Breaches {
		br := &r.Breaches[i]
		best, who := 3.0, ""
		for _, tr := range tracks {
			if q, ok := where(tr.Username, br.T); ok {
				if d := math.Hypot(float64(q.X-br.X), float64(q.Y-br.Y)) + math.Abs(float64(q.Z+1.5-br.Z)); d < best {
					best, who = d, tr.Username
				}
			}
		}
		if who == "" {
			continue
		}
		br.Owner = who
		if br.TeamIndex < 0 {
			br.TeamIndex = teamOf(who)
		}
		soft := 0
		tally := map[string]int{}
		for _, h := range byOwner[who] {
			// map panels only: a barricade or a reinforcement is not opened by hand
			if h.t < br.T-0.4 || h.t > br.End+0.4 || h.panel>>32 == 0 {
				continue
			}
			soft++
			tally[hitCause[h.cause]]++
		}
		for w, n := range tally {
			if br.By == "" || n > tally[br.By] || (n == tally[br.By] && w < br.By) {
				br.By = w
			}
		}
		br.NoWall = soft == 0
	}
}

// chargeOwner is whose charge a placed or thrown object is: the player whose loadout has its item, else the one on its
// operator, else whoever was next to it when it showed up.
func (r *Reader) chargeOwner(kd spawnKind, ps []utilPt, what string, opOf map[string]string, where func(string, float32) (TrackPoint, bool), teamOf func(string) int) (string, int) {
	item := fmt.Sprintf("%X", kd.item)
	l := []string{}
	for _, lo := range r.Loadouts {
		if lo.OpGadget == item || lo.SecGadget == item {
			l = append(l, lo.Username)
		}
	}
	if len(l) == 0 && chargeOp[what] != "" {
		for _, p := range r.Header.Players {
			if opOf[p.Username] == chargeOp[what] {
				l = append(l, p.Username)
			}
		}
	}
	if len(l) == 1 {
		return l[0], teamOf(l[0])
	}
	if len(l) == 0 {
		for _, tr := range r.Tracks {
			l = append(l, tr.Username)
		}
	}
	best, who := 6.0, ""
	if len(ps) > 0 {
		for _, u := range l {
			if q, ok := where(u, ps[0].t); ok {
				if d := math.Hypot(float64(q.X-ps[0].x), float64(q.Y-ps[0].y)) + math.Abs(float64(q.Z-ps[0].z)); d < best {
					best, who = d, u
				}
			}
		}
	}
	if who == "" {
		return "", -1
	}
	return who, teamOf(who)
}
