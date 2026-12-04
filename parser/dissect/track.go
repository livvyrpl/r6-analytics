package dissect

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

// Tracks: where every player was during the round, for the 2D replay.
//
// The decompressed replay is a list of numbered frames (about 30 a second):
// [frame number u32][size u32][size bytes][4 bytes]. The positions come first,
// then a second run of frames (numbered from 0 again) that holds the round clock
// (18 37 46 6C 04 <ms left>) and the kill feed. Both runs use the same frame numbers,
// so each position gets its time from the clock frame with the same number.
//
// A position record is the marker 60 73 85 FE. The 4 bytes 12 before the marker are
// the object it belongs to. The byte after the marker is a flags byte; when 0x80 is set,
// x, y and z follow two bytes later.
//
// Player objects are named in the replay's opening part (before the first frame) in the
// same order as the header's player list.

type TrackPoint struct {
	T float32 `json:"t"` // seconds since the start of prep
	X float32 `json:"x"`
	Y float32 `json:"y"`
	Z float32 `json:"z"`
	// which way the player faces, in degrees in the map's x-y plane (0 is +x, 90 is +y); NaN when not known yet
	Yaw float32 `json:"yaw"`
}

// MarshalJSON writes a point as [t, x, y, z, yaw] with two decimals (yaw a whole degree, left out when not known), to keep rounds small.
func (p TrackPoint) MarshalJSON() ([]byte, error) {
	if p.Yaw != p.Yaw {
		return []byte(fmt.Sprintf("[%.2f,%.2f,%.2f,%.2f]", p.T, p.X, p.Y, p.Z)), nil
	}
	return []byte(fmt.Sprintf("[%.2f,%.2f,%.2f,%.2f,%.0f]", p.T, p.X, p.Y, p.Z, p.Yaw)), nil
}

type PlayerTrack struct {
	Username  string       `json:"username"`
	TeamIndex int          `json:"teamIndex"`
	Points    []TrackPoint `json:"points"`
}

// an operator's own drones, by their code
func droneKind(k spawnKind) string {
	switch {
	case k.n == 162 && k.a == 0xF6E54772:
		return "Shock Drone"
	case k.n == 158 && k.a == 0xF6E54772:
		return "Yokai"
	case k.n == 158 && k.a == 0x86604C72:
		return "RCE-Ratero"
	case k.n == 166 && k.a == 0xF6E54772:
		return "Kludge Drone"
	}
	return ""
}

var droneOp = map[string]string{"Shock Drone": "TWITCH", "Yokai": "ECHO", "RCE-Ratero": "FLORES", "Kludge Drone": "BRAVA"}

// DroneTrack is one drone: where it went, and the player who most likely threw it (nearest when it first moved).
type DroneTrack struct {
	Owner     string       `json:"owner"`
	TeamIndex int          `json:"teamIndex"`
	Points    []TrackPoint `json:"points"`
	Kind      string       `json:"kind,omitempty"` // an operator's own drone
	End       float32      `json:"end,omitempty"`  // when it left the round (shot or picked up), seconds since prep start
}

type RoundClock struct {
	PrepSeconds   float32            `json:"prepSeconds"`   // how long prep lasted in the replay
	ActionStart   float32            `json:"actionStart"`   // seconds since prep start when the action phase began
	ActionSeconds float32            `json:"actionSeconds"` // the action timer at its start (usually 180)
	End           float32            `json:"end"`
	Deaths        map[string]float32 `json:"deaths,omitempty"` // seconds since prep start, from the kill feed           // the last point in time with positions
}

type frameRef struct {
	num   uint32
	start int // offset of the frame header
	end   int // offset just past the frame body
}

var positionMarker = []byte{0x60, 0x73, 0x85, 0xFE}
var clockMarker = []byte{0x18, 0x37, 0x46, 0x6C, 0x04}

func u32(b []byte, o int) (uint32, bool) {
	if o < 0 || o+4 > len(b) {
		return 0, false
	}
	return binary.LittleEndian.Uint32(b[o:]), true
}

// chainAt says whether a run of n frames in a row starts at p.
func chainAt(b []byte, p int, n int) bool {
	f, ok := u32(b, p)
	if !ok {
		return false
	}
	q := p
	for i := 0; i < n; i++ {
		s, ok := u32(b, q+4)
		if !ok || s > 1<<20 {
			return false
		}
		r := q + 8 + int(s) + 4
		v, ok := u32(b, r)
		if !ok || v <= f || v > f+64 {
			return false
		}
		q = r
		f = v
	}
	return true
}

// walkFrames finds every frame from the first one on.
func walkFrames(b []byte, from int) []frameRef {
	out := make([]frameRef, 0, 16384)
	p := -1
	for q := from; q+8 < len(b); q++ {
		f, _ := u32(b, q)
		s, _ := u32(b, q+4)
		if f <= 3 && s > 8 && s < 1<<20 && chainAt(b, q, 5) {
			p = q
			break
		}
	}
	if p < 0 {
		return out
	}
	for p+8 <= len(b) {
		f, _ := u32(b, p)
		s, _ := u32(b, p+4)
		end := p + 8 + int(s)
		if end > len(b) || s > 1<<20 {
			break
		}
		out = append(out, frameRef{f, p, end})
		r := end + 4
		if v, ok := u32(b, r); ok && (v == f+1 || (v > f && v <= f+64 && chainAt(b, r, 3))) {
			p = r
			continue
		}
		// lost the chain: first look for the same numbers going on (from inside this frame, in case its size was wrong),
		// then for a new run that starts again from 0
		found := -1
		for q := p + 8; q+8 < len(b); q++ {
			v, _ := u32(b, q)
			if ((v > f && v <= f+400) || (v <= 3 && q >= end)) && chainAt(b, q, 4) {
				found = q
				break
			}
		}
		if found < 0 {
			break
		}
		p = found
	}
	return out
}

func (r *Reader) buildTracks() {
	b := r.b
	if len(b) < 1<<16 {
		return
	}
	frames := walkFrames(b, 0)
	if len(frames) < 100 {
		return
	}
	// split into runs where the numbering starts again
	runOf := make([]int, len(frames))
	run := 0
	for i := 1; i < len(frames); i++ {
		if frames[i].num+16 < frames[i-1].num {
			run++
		}
		runOf[i] = run
	}
	frameIndexAt := func(o int) int {
		i := sort.Search(len(frames), func(i int) bool { return frames[i].start > o }) - 1
		if i < 0 || o >= frames[i].end {
			return -1
		}
		return i
	}
	// the clock: ms left for each frame number
	type tick struct {
		num uint32
		ms  uint32
	}
	ticks := make([]tick, 0, 8192)
	for i := 0; ; {
		k := bytes.Index(b[i:], clockMarker)
		if k < 0 {
			break
		}
		o := i + k
		ms, okm := u32(b, o+5)
		if fi := frameIndexAt(o); fi >= 0 && okm {
			ticks = append(ticks, tick{frames[fi].num, ms})
		}
		i = o + len(clockMarker)
	}
	if len(ticks) < 50 {
		return
	}
	sort.Slice(ticks, func(i, j int) bool { return ticks[i].num < ticks[j].num })
	// prep counts down, then the action timer jumps up and counts down
	actionAt := -1
	for i := 1; i < len(ticks); i++ {
		if ticks[i].ms > ticks[i-1].ms+5000 {
			actionAt = i
			break
		}
	}
	// When the clock was not found from the very start, the missing part is filled in with the usual
	// 45 seconds of prep and 180 of action.
	inAction := ticks[0].ms > 46000
	if inAction {
		actionAt = 0
	}
	// Seconds since prep start at each tick. The timer counts down; when it jumps up (action starts,
	// or the defuser timer after a plant) the count carries on from where it was. A timer of 0 means
	// the round is over and the clock stopped, so those ticks are left out and time runs on by frame number.
	type stamp struct {
		num uint32
		sec float64
		ms  uint32
	}
	stamps := make([]stamp, 0, len(ticks))
	var acc float64
	if ticks[0].num > frames[0].num+60 {
		// seconds per frame number, from the clock itself
		var sum float64
		var cnt uint32
		for i := 1; i < len(ticks); i++ {
			if ticks[i].ms < ticks[i-1].ms && ticks[i].num > ticks[i-1].num && ticks[i-1].ms-ticks[i].ms < 2000 {
				sum += float64(ticks[i-1].ms-ticks[i].ms) / 1000
				cnt += ticks[i].num - ticks[i-1].num
			}
		}
		pf := 1.0 / 30
		if cnt > 0 {
			pf = sum / float64(cnt)
		}
		acc = float64(ticks[0].num-frames[0].num) * pf
	}
	prevMs := ticks[0].ms
	var prepLen float64

	for _, t := range ticks {
		if t.ms == 0 {
			continue
		}
		if t.ms <= prevMs {
			acc += float64(prevMs-t.ms) / 1000
		} else if prepLen == 0 && t.ms > prevMs+5000 {
			prepLen = acc

		}
		prevMs = t.ms
		if len(stamps) > 0 && stamps[len(stamps)-1].num == t.num {
			continue
		}
		stamps = append(stamps, stamp{t.num, acc, t.ms})
	}
	if len(stamps) < 10 {
		return
	}
	perFrame := 1.0 / 30
	if n := len(stamps); n > 10 && stamps[n-1].num > stamps[0].num {
		perFrame = (stamps[n-1].sec - stamps[0].sec) / float64(stamps[n-1].num-stamps[0].num)
	}
	elapsed := func(num uint32) float32 {
		i := sort.Search(len(stamps), func(i int) bool { return stamps[i].num >= num })
		if i == 0 {
			return float32(math.Max(0, stamps[0].sec-float64(stamps[0].num-num)*perFrame))
		}
		if i >= len(stamps) {
			l := stamps[len(stamps)-1]
			return float32(l.sec + float64(num-l.num)*perFrame)
		}
		a, c := stamps[i-1], stamps[i]
		return float32(a.sec + (c.sec-a.sec)*float64(num-a.num)/float64(c.num-a.num))
	}
	r.elapsedFn = elapsed
	// Player bodies. Records with flag 0x80 (position) and 0x08 or 0x10 set, second byte small.
	// Defenders' bodies are there from the start of prep; attackers' bodies appear when the action phase starts.
	// Each team's bodies are named in the replay's opening part in the same order as that team's players.
	first := frames[0].start
	type obj struct {
		id     uint32
		at     int
		count  int
		firstT float32
		firstN uint32
		points []TrackPoint
		lastT  float32
		yaw    float32
		hitT   float32 // a drone's last record with the 4 bit in its second byte (it sends one when it is shot)
		anyT   float32 // the time of its very last record
	}
	objs := map[uint32]*obj{}
	// drones: position records without the player bits (flags 0x80 with 0x40 or 0x20, not 0x18)
	drones := map[uint32]*obj{}
	// placed objects (first full record) and the ones fixed to a wall or hatch panel (reinforcements)
	placed := map[uint32]Fixture{}
	onPanel := map[uint32]bool{}
	posRun := -1
	for fi, fr := range frames {
		if posRun >= 0 && runOf[fi] != posRun {
			continue
		}
		body := b[fr.start+8 : fr.end]
		for i := 0; ; {
			k := bytes.Index(body[i:], positionMarker)
			if k < 0 {
				break
			}
			m := fr.start + 8 + i + k
			i += k + len(positionMarker)
			if m-12 < 0 || m+18 > len(b) {
				continue
			}
			fl := b[m+4]
			isDrone := fl&0x18 == 0 && fl&0x60 != 0
			if fl&0x80 == 0 || (fl&0x18 == 0 && !isDrone) || b[m+5] > 8 {
				continue
			}
			if z, _ := u32(b, m-8); z != 0 {
				continue
			}
			// a reinforcement is an object fixed to one of the map's wall or hatch panels: C0 04 01 04 then the panel's id
			if fl == 0xC0 && b[m+5] == 4 && m+12 <= len(b) && b[m+6] == 1 && b[m+7] == 4 {
				id, _ := u32(b, m-12)
				onPanel[id] = true
				continue
			}
			x := math.Float32frombits(binary.LittleEndian.Uint32(b[m+6:]))
			y := math.Float32frombits(binary.LittleEndian.Uint32(b[m+10:]))
			z := math.Float32frombits(binary.LittleEndian.Uint32(b[m+14:]))
			ax, ay := math.Abs(float64(x)), math.Abs(float64(y))
			if x != x || y != y || z != z || ax > 500 || ay > 500 || math.Abs(float64(z)) > 100 || (ax < 0.05 && ay < 0.05) || (ax != 0 && ax < 1e-6) || (ay != 0 && ay < 1e-6) {
				continue
			}
			// where a placed object stands: its first full record (flags C0, then 1 = position, or 3 = position and turn)
			if fl&0xC0 == 0xC0 && fl&0x18 == 0 && (b[m+5] == 1 || b[m+5] == 3) {
				id, _ := u32(b, m-12)
				if _, ok := placed[id]; !ok {
					// a panel sent without a turn lies flat: a hatch
					p := Fixture{T: elapsed(fr.num), X: x, Y: y, Z: z, Hatch: b[m+5] == 1}
					if b[m+5] == 3 && m+38 <= len(b) {
						var q [4]float64
						for j := range q {
							q[j] = float64(math.Float32frombits(binary.LittleEndian.Uint32(b[m+22+4*j:])))
						}
						if n := math.Sqrt(q[0]*q[0] + q[1]*q[1] + q[2]*q[2] + q[3]*q[3]); math.Abs(n-1) < 0.02 {
							qx, qy, qz, qw := q[0], q[1], q[2], q[3]
							// the panel's own x runs along the wall
							p.Angle = float32(math.Round(math.Atan2(2*(qx*qy+qz*qw), 1-2*(qy*qy+qz*qz)) * 180 / math.Pi))
							// its own y points up on a wall; lying flat (y sideways) it is a hatch (checked against the
							// hatches drawn on Villa's floor plans)
							if math.Abs(2*(qy*qz+qx*qw)) < 0.5 {
								p.Hatch = true
							}
						}
					}
					placed[id] = p
				}
			}
			if posRun < 0 {
				posRun = runOf[fi]
			}
			id, _ := u32(b, m-12)
			set := objs
			if isDrone {
				set = drones
			}
			o := set[id]
			t := elapsed(fr.num)
			if o == nil {
				o = &obj{id: id, at: -1, firstT: t, firstN: fr.num, lastT: -1, yaw: float32(math.NaN()), hitT: -1}
				set[id] = o
			}
			o.count++
			o.anyT = t
			if isDrone && b[m+5]&4 != 0 {
				o.hitT = t
			}
			// facing: in the main movement record (flags B8 or DC, then 3) a unit quaternion (x, y, z, w) follows 18 bytes after the flags.
			// Its turn about the up axis, plus 90 degrees, is the way the player faces (checked against running direction).
			if (fl == 0xB8 || fl == 0xDC) && b[m+5] == 3 && m+38 <= len(b) {
				var q [4]float64
				for j := range q {
					q[j] = float64(math.Float32frombits(binary.LittleEndian.Uint32(b[m+22+4*j:])))
				}
				if n := math.Sqrt(q[0]*q[0] + q[1]*q[1] + q[2]*q[2] + q[3]*q[3]); math.Abs(n-1) < 0.02 {
					qx, qy, qz, qw := q[0], q[1], q[2], q[3]
					yaw := math.Atan2(2*(qw*qz+qx*qy), 1-2*(qy*qy+qz*qz))*180/math.Pi + 90
					if yaw > 180 {
						yaw -= 360
					}
					o.yaw = float32(yaw)
				}
			}
			// a drone's turn: the same quaternion right after its position (records C0 or E0, then 3)
			if isDrone && b[m+5] == 3 && m+38 <= len(b) {
				var q [4]float64
				for j := range q {
					q[j] = float64(math.Float32frombits(binary.LittleEndian.Uint32(b[m+22+4*j:])))
				}
				if n := math.Sqrt(q[0]*q[0] + q[1]*q[1] + q[2]*q[2] + q[3]*q[3]); math.Abs(n-1) < 0.02 {
					qx, qy, qz, qw := q[0], q[1], q[2], q[3]
					yaw := math.Atan2(2*(qw*qz+qx*qy), 1-2*(qy*qy+qz*qz))*180/math.Pi + droneYawFix
					for yaw > 180 {
						yaw -= 360
					}
					for yaw <= -180 {
						yaw += 360
					}
					o.yaw = float32(yaw)
				}
			}
			// about 10 points a second is enough to draw
			if o.lastT >= 0 && t < o.lastT+0.1 {
				continue
			}
			o.lastT = t
			o.points = append(o.points, TrackPoint{t, x, y, z, o.yaw})
		}
	}
	// Defenders' bodies are there from the first frames. Attackers' bodies appear together when the
	// action phase starts (some seconds of frames later); bodies that show up later still are not players.
	var def, att, rest []*obj
	minT := float32(math.MaxFloat32)
	for _, o := range objs {
		if o.count >= 40 && o.firstT < minT {
			minT = o.firstT
		}
	}
	for _, o := range objs {
		if o.count < 40 {
			continue
		}
		var key [4]byte
		binary.LittleEndian.PutUint32(key[:], o.id)
		// the order they are named in the replay: in its opening part if there, else where they first come up
		if k := bytes.Index(b[:first], key[:]); k >= 0 {
			o.at = k
		} else {
			o.at = first + bytes.Index(b[first:], key[:])
		}
		if o.firstT <= minT+3 {
			def = append(def, o)
		} else {
			rest = append(rest, o)
		}
	}
	if len(rest) > 0 {
		sort.Slice(rest, func(i, j int) bool { return rest[i].firstT < rest[j].firstT })
		// the attackers' spawn: the first moment several bodies appear within a few seconds of each other
		start := rest[0].firstT
		for i := range rest {
			n := 0
			for j := i; j < len(rest) && rest[j].firstT <= rest[i].firstT+5; j++ {
				n++
			}
			if n >= 3 || n == len(rest)-i {
				start = rest[i].firstT
				break
			}
		}
		for _, o := range rest {
			// late spawns count too, but not something that appears later and is gone within seconds (a gadget)
			life := float32(0)
			if len(o.points) > 0 {
				life = o.points[len(o.points)-1].T - o.firstT
			}
			if o.firstT >= start && (o.firstT <= start+10 || (o.firstT <= start+30 && life > 20)) {
				att = append(att, o)
			}
		}
		if prepLen == 0 {
			prepLen = float64(start)
		}
	}
	// A team can play with 4 (or fewer): each side keeps only as many bodies as it has players listed.
	size := map[TeamRole]int{}
	for _, p := range r.Header.Players {
		if p.TeamIndex >= 0 && p.TeamIndex < len(r.Header.Teams) {
			size[r.Header.Teams[p.TeamIndex].Role]++
		}
	}
	// A player who stands still has no positions: someone who waits at spawn is first seen when they move. A team short of
	// bodies gets the longest-lived ones left over (not drones or gadgets, which are short-lived or also move as drones;
	// Iana's copy lasts under 20 seconds).
	if len(rest) > 0 && len(att) > 0 {
		in := map[uint32]bool{}
		for _, o := range att {
			in[o.id] = true
		}
		start := att[0].firstT
		late := make([]*obj, 0)
		for _, o := range rest {
			if len(o.points) == 0 || in[o.id] || o.count < 150 || drones[o.id] != nil {
				continue
			}
			if o.firstT > start && o.points[len(o.points)-1].T-o.firstT > 25 {
				late = append(late, o)
			}
		}
		sort.Slice(late, func(i, j int) bool { return late[i].count > late[j].count })
		for _, o := range late {
			if len(att) >= size[Attack] || len(att) >= 5 {
				break
			}
			att = append(att, o)
		}
		// until they move they are where they were first seen
		for _, o := range att {
			if len(o.points) > 0 && o.firstT > start+1 {
				p := o.points[0]
				p.T = start
				o.points = append([]TrackPoint{p}, o.points...)
			}
		}
	}
	pick := func(l []*obj, k int) []*obj {
		sort.Slice(l, func(i, j int) bool { return l[i].count > l[j].count })
		if k <= 0 || k > 5 {
			k = 5
		}
		if len(l) > k {
			l = l[:k]
		}
		sort.Slice(l, func(i, j int) bool { return l[i].at < l[j].at })
		return l
	}
	def, att = pick(def, size[Defense]), pick(att, size[Attack])
	// When each player died: the frame its kill feed record is in (the timer text is ambiguous after a plant).
	death := map[string]float64{}
	for name, o := range r.killOffset {
		if fi := frameIndexAt(o); fi >= 0 {
			death[name] = float64(elapsed(frames[fi].num))
		}
	}
	roundEnd := stamps[len(stamps)-1].sec
	lastT := func(o *obj) float64 {
		if len(o.points) == 0 {
			return 0
		}
		return float64(o.points[len(o.points)-1].T)
	}
	// Each team's bodies go to its players: the death times decide first, the order in the replay second.
	tracks := make([]PlayerTrack, 0, 10)
	bodyIDs := map[string]uint32{}
	var end float32
	for ti, team := range r.Header.Teams {
		group := def
		if team.Role == Attack {
			group = att
		}
		pl := make([]int, 0, 5)
		for i, p := range r.Header.Players {
			if p.TeamIndex == ti {
				pl = append(pl, i)
			}
		}
		cost := func(oi, pi int) float64 {
			o, name := group[oi], r.Header.Players[pl[pi]].Username
			c := 0.0
			e := lastT(o)
			if d, ok := death[name]; ok {
				c += math.Min(60, math.Abs(e-d))
			} else if e < roundEnd-3 {
				// the kill feed can miss a death, so ending early counts for less than a death that does not match
				c += math.Min(15, roundEnd-3-e)
			}
			return c
		}
		// Every player gets one body or none (left before the round, or disconnected); a body goes to one player at most.
		// Leaving a player without a body costs more than any fit, so bodies are only left over when there are more of them.
		const noBody = 70.0
		best, bestC := make([]int, len(pl)), math.Inf(1)
		perm := make([]int, len(pl))
		used := make([]bool, len(group))
		var try func(k int, c float64, free int)
		try = func(k int, c float64, free int) {
			if c >= bestC {
				return
			}
			if k == len(pl) {
				bestC = c
				copy(best, perm)
				return
			}
			for oi := range group {
				if used[oi] {
					continue
				}
				// the replay names each team in player order: a small cost for every pair that comes out of order
				inv := 0
				for j := 0; j < k; j++ {
					if perm[j] > oi {
						inv++
					}
				}
				used[oi] = true
				perm[k] = oi
				try(k+1, c+cost(oi, k)+0.3*float64(inv), free-1)
				used[oi] = false
			}
			// no body for this player: only worth trying when there are fewer bodies than players left
			if free < len(pl)-k {
				perm[k] = -1
				try(k+1, c+noBody, free)
			}
		}
		try(0, 0, len(group))
		for k := range pl {
			if best[k] < 0 {
				continue
			}
			o := group[best[k]]
			p := r.Header.Players[pl[k]]
			bodyIDs[p.Username] = o.id
			tracks = append(tracks, PlayerTrack{Username: p.Username, TeamIndex: ti, Points: o.points})
			if e := float32(lastT(o)); e > end {
				end = e
			}
		}
	}
	r.Tracks = tracks
	bodyOf := map[uint32]string{}
	for u, id := range bodyIDs {
		bodyOf[id] = u
	}
	// Drones that went somewhere (moved 15 m or more over 2 seconds or more), each given to the nearest player when it
	// first moved: where that player was then, or where they spawn if their body is not there yet (attackers in prep).
	posAt := func(tr PlayerTrack, t float32) (TrackPoint, bool) {
		if len(tr.Points) == 0 {
			return TrackPoint{}, false
		}
		i := sort.Search(len(tr.Points), func(i int) bool { return tr.Points[i].T > t })
		if i == 0 {
			return tr.Points[0], true
		}
		return tr.Points[i-1], true
	}
	dl := make([]*obj, 0)
	for _, o := range drones {
		if o.count < 60 || len(o.points) < 2 {
			continue
		}
		var path float64
		for i := 1; i < len(o.points); i++ {
			path += math.Hypot(float64(o.points[i].X-o.points[i-1].X), float64(o.points[i].Y-o.points[i-1].Y))
		}
		if path < 15 || o.points[len(o.points)-1].T-o.points[0].T < 2 {
			continue
		}
		dl = append(dl, o)
	}
	sort.Slice(dl, func(i, j int) bool { return dl[i].firstT < dl[j].firstT })
	if len(dl) > 40 {
		dl = dl[:40]
	}
	// in prep each attacker throws one drone from where they spawn: pair those one to one, closest pairs first
	prepOwner := map[*obj]int{}
	if prepLen > 0 {
		type pair struct {
			o    *obj
			ti   int
			dist float64
		}
		pairs := []pair{}
		for _, o := range dl {
			if o.firstT >= float32(prepLen) {
				continue
			}
			for ti, tr := range tracks {
				if tr.TeamIndex < 0 || tr.TeamIndex >= len(r.Header.Teams) || r.Header.Teams[tr.TeamIndex].Role != Attack || len(tr.Points) == 0 {
					continue
				}
				q, p0 := tr.Points[0], o.points[0]
				pairs = append(pairs, pair{o, ti, math.Hypot(float64(q.X-p0.X), float64(q.Y-p0.Y))})
			}
		}
		sort.Slice(pairs, func(i, j int) bool { return pairs[i].dist < pairs[j].dist })
		usedT := map[int]bool{}
		for _, p := range pairs {
			if _, done := prepOwner[p.o]; done || usedT[p.ti] {
				continue
			}
			prepOwner[p.o] = p.ti
			usedT[p.ti] = true
		}
	}
	r.Drones = make([]DroneTrack, 0, len(dl))
	droneIDs := make([]uint32, 0, len(dl))
	for _, o := range dl {
		droneIDs = append(droneIDs, o.id)
		if ti, ok := prepOwner[o]; ok {
			r.Drones = append(r.Drones, DroneTrack{Owner: tracks[ti].Username, TeamIndex: tracks[ti].TeamIndex, Points: o.points})
			continue
		}
		p0 := o.points[0]
		d := DroneTrack{TeamIndex: -1, Points: o.points}
		best := math.Inf(1)
		for _, tr := range tracks {
			q, ok := posAt(tr, p0.T)
			if !ok {
				continue
			}
			if dist := math.Hypot(float64(q.X-p0.X), float64(q.Y-p0.Y)) + math.Abs(float64(q.Z-p0.Z)); dist < best {
				best, d.Owner, d.TeamIndex = dist, tr.Username, tr.TeamIndex
			}
		}
		r.Drones = append(r.Drones, d)
	}
	c := RoundClock{End: end}
	if prepLen > 0 {
		c.PrepSeconds = float32(prepLen)
		c.ActionStart = float32(prepLen)
		c.ActionSeconds = 180
		if actionAt > 0 {
			c.ActionSeconds = float32(ticks[actionAt].ms) / 1000
		}
	}
	c.Deaths = map[string]float32{}
	for k, v := range death {
		c.Deaths[k] = float32(v)
	}
	r.Clock = &c
	// What each object is: its creation record (61 73 85 FE) has a kind number just before it (130 reinforcement or
	// barricade, 142 gadget, 146 operator gadget, 150 deployable shield) and two codes 60 and 64 bytes after it.
	kinds := map[uint32]spawnKind{}
	for i := 0; ; {
		k := bytes.Index(b[i:], createMarker)
		if k < 0 {
			break
		}
		M := i + k
		i = M + 4
		if M < 4 || M+68 > len(b) || b[M+7] != 0xF0 {
			continue
		}
		id := binary.LittleEndian.Uint32(b[M+4:])
		if _, ok := kinds[id]; ok {
			continue
		}
		kd := spawnKind{n: binary.LittleEndian.Uint32(b[M-4:]), a: binary.LittleEndian.Uint32(b[M+60:]), b: binary.LittleEndian.Uint32(b[M+64:])}
		// the game item id (5 bytes): right after the first code for a gadget, after the second for an operator gadget or shield
		if M+70 <= len(b) {
			i1 := uint64(binary.LittleEndian.Uint32(b[M+61:])) | uint64(b[M+65])<<32
			i2 := uint64(binary.LittleEndian.Uint32(b[M+65:])) | uint64(b[M+69])<<32
			kd.item = i1
			if kd.n != 142 && i2>>32 >= 0x30 && i2>>32 < 0x80 {
				kd.item = i2
			}
		}
		kinds[id] = kd
	}
	// when an object leaves the round (63 73 85 FE: a gadget destroyed or gone off, a reinforcement breached)
	gone := map[uint32]float32{}
	for fi, fr := range frames {
		if runOf[fi] != posRun {
			continue
		}
		body := b[fr.start+8 : fr.end]
		for i := 0; ; {
			k := bytes.Index(body[i:], removeMarker)
			if k < 0 {
				break
			}
			m := fr.start + 8 + i + k
			i += k + len(removeMarker)
			if m-12 < 0 {
				continue
			}
			if z, _ := u32(b, m-8); z != 0 {
				continue
			}
			id, _ := u32(b, m-12)
			if _, ok := gone[id]; !ok {
				gone[id] = elapsed(fr.num)
			}
		}
	}
	// reinforcements, in the order they went up (razorblooms, barbed wire and the like sit on panels too, but are gadgets)
	r.Reinforced = make([]Fixture, 0, 24)
	// Kind 130 is a reinforcement or a barricade; its second code tells them apart (checked on Bank and Clubhouse):
	// 70 .. .. 35 is a reinforced wall (at floor height), 09 10 5A 35 a reinforced hatch, and the other 09 10 .. 35
	// (6A, 6B, 69, 6C) are barricades on doors and windows (2.2 to 2.9 m up), which are left out
	bound := map[uint32]bool{}
	for id := range onPanel {
		bound[id] = true
	}
	// (some replays don't have the record that ties it to its panel, so the kind and codes decide: 1CA56E9A is one that is up,
	// 133B51F7 one still carried)
	for id, kd := range kinds {
		if kd.n == 130 && kd.a == 0x1CA56E9A && (kd.b>>24 == 0x70 || kd.b>>8 == 0x09105A) {
			onPanel[id] = true
		}
	}
	// in some replays its place is only in its first state record (flags E0 1F: x, y, z, then its turn)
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
			if m-12 < 0 || m+34 > len(b) || b[m+4] != 0xE0 || b[m+5] != 0x1F {
				continue
			}
			id, _ := u32(b, m-12)
			if _, ok := placed[id]; ok || !onPanel[id] {
				continue
			}
			x, y, z := f32at(b, m+6), f32at(b, m+10), f32at(b, m+14)
			if x != x || y != y || z != z || z < -90 || math.Abs(float64(x)) > 500 || math.Abs(float64(y)) > 500 || z > 100 || (math.Abs(float64(x)) < 0.05 && math.Abs(float64(y)) < 0.05) {
				continue
			}
			p := Fixture{T: elapsed(fr.num), X: x, Y: y, Z: z}
			qx, qy, qz, qw := float64(f32at(b, m+18)), float64(f32at(b, m+22)), float64(f32at(b, m+26)), float64(f32at(b, m+30))
			if n := math.Sqrt(qx*qx + qy*qy + qz*qz + qw*qw); math.Abs(n-1) < 0.02 {
				p.Angle = float32(math.Round(math.Atan2(2*(qx*qy+qz*qw), 1-2*(qy*qy+qz*qz)) * 180 / math.Pi))
			}
			placed[id] = p
		}
	}
	for id := range onPanel {
		if p, ok := placed[id]; ok && kinds[id].n == 130 {
			code := kinds[id].b
			if code>>16 == 0x0910 {
				if code>>8 != 0x09105A {
					continue
				}
				p.Hatch = true
			} else if code>>24 == 0x70 {
				p.Hatch = false
			}
			if e, ok := gone[id]; ok && e > p.T {
				p.End = e
			}
			p.loose = !bound[id]
			r.Reinforced = append(r.Reinforced, p)
		}
	}
	sort.Slice(r.Reinforced, func(i, j int) bool { return r.Reinforced[i].T < r.Reinforced[j].T })
	// one panel can come up twice: the first is kept
	once := r.Reinforced[:0]
	for _, f := range r.Reinforced {
		dup := false
		for _, o := range once {
			if o.Hatch == f.Hatch && math.Hypot(float64(o.X-f.X), float64(o.Y-f.Y)) < 0.3 && math.Abs(float64(o.Z-f.Z)) < 1 {
				dup = true
			}
		}
		if !dup {
			once = append(once, f)
		}
	}
	// a team has 10: above that, ones never tied to a panel were not finished
	for i := len(once) - 1; i >= 0 && len(once) > 10; i-- {
		if once[i].loose {
			once = append(once[:i], once[i+1:]...)
		}
	}
	r.Reinforced = once
	// gadgets: where each one came to rest on the map (thrown ones fly first), when, and the player nearest to it then
	type gp struct{ t, x, y, z float32 }
	gpts := map[uint32][]gp{}
	for fi, fr := range frames {
		if runOf[fi] != posRun {
			continue
		}
		body := b[fr.start+8 : fr.end]
		for i := 0; ; {
			k := bytes.Index(body[i:], positionMarker)
			if k < 0 {
				break
			}
			m := fr.start + 8 + i + k
			i += k + len(positionMarker)
			if m-12 < 0 || m+18 > len(b) || b[m+4]&0x80 == 0 || b[m+5] > 8 {
				continue
			}
			id, _ := u32(b, m-12)
			kd, ok := kinds[id]
			if !ok || (kd.n != 142 && kd.n != 146 && kd.n != 150) {
				continue
			}
			x := math.Float32frombits(binary.LittleEndian.Uint32(b[m+6:]))
			y := math.Float32frombits(binary.LittleEndian.Uint32(b[m+10:]))
			z := math.Float32frombits(binary.LittleEndian.Uint32(b[m+14:]))
			ax, ay := math.Abs(float64(x)), math.Abs(float64(y))
			// positions next to nothing (under 1.5 m from the map's middle) are relative to a holder: carried, not placed
			if x != x || y != y || z != z || ax > 500 || ay > 500 || math.Abs(float64(z)) > 100 || (ax < 3 && ay < 3 && math.Abs(float64(z)) < 3) {
				continue
			}
			gpts[id] = append(gpts[id], gp{elapsed(fr.num), x, y, z})
		}
	}
	r.Gadgets = make([]Gadget, 0, 32)
	for id, pts := range gpts {
		kd := kinds[id]
		last := pts[len(pts)-1]
		// things carried around for a long way (a shield in hand) are not put down
		far := 0.0
		for _, q := range pts {
			far = math.Max(far, math.Hypot(float64(q.x-last.x), float64(q.y-last.y)))
		}
		rest := last.t
		for j := len(pts) - 1; j >= 0; j-- {
			q := pts[j]
			if math.Hypot(float64(q.x-last.x), float64(q.y-last.y))+math.Abs(float64(q.z-last.z)) > 0.4 {
				break
			}
			rest = q.t
		}
		if far > 25 || (len(pts) > 200 && far > 6 && last.t-rest < 3) {
			continue
		}
		// the flight that ended there: back from where it came to rest, as long as it kept moving
		from := len(pts) - 1
		for from > 0 && pts[from].t >= rest {
			from--
		}
		for from > 0 && pts[from].t-pts[from-1].t < 0.6 && math.Hypot(float64(pts[from].x-pts[from-1].x), float64(pts[from].y-pts[from-1].y)) < 6 {
			from--
		}
		g := Gadget{T: rest, X: last.x, Y: last.y, Z: last.z, Kind: int(kd.n), Code: fmt.Sprintf("%08X", kd.a), Code2: fmt.Sprintf("%08X", kd.b), TeamIndex: -1}
		if f := pts[from]; f.t < rest && rest-f.t < 8 && math.Hypot(float64(f.x-last.x), float64(f.y-last.y)) > 0.6 {
			g.T0, g.SX, g.SY = f.t, f.x, f.y
		}
		// a gadget that keeps sending its state while it stands (an ADS, a shield) and stops well before the round ends
		// was destroyed or picked up then
		after := 0
		for _, q := range pts {
			if q.t >= rest {
				after++
			}
		}
		if after >= 30 && float64(last.t) < roundEnd-3 {
			g.End = last.t
		}
		if e, ok := gone[id]; ok && e >= rest && (g.End == 0 || e < g.End) {
			g.End = e
		}
		if kd.item != 0 {
			g.Item = fmt.Sprintf("%X", kd.item)
		}
		// whose loadout has this item: theirs (when two players carry the same one, the nearer of them)
		carriers := map[string]bool{}
		for _, lo := range r.Loadouts {
			if g.Item != "" && (lo.OpGadget == g.Item || lo.SecGadget == g.Item) {
				carriers[lo.Username] = true
			}
		}
		best := math.Inf(1)
		inPrep := prepLen > 0 && float64(rest) < prepLen
		for _, tr := range tracks {
			// during prep only the defenders are inside, so whatever goes down then is one of theirs
			if len(carriers) > 0 && !carriers[tr.Username] {
				continue
			}
			if len(carriers) == 0 && inPrep && (tr.TeamIndex < 0 || tr.TeamIndex >= len(r.Header.Teams) || r.Header.Teams[tr.TeamIndex].Role != Defense) {
				continue
			}
			// who was next to it when it first showed up (a thrown one starts in the thrower's hand)
			q, ok := posAt(tr, pts[0].t)
			if !ok {
				q, ok = posAt(tr, rest)
			}
			if !ok {
				continue
			}
			if d := math.Hypot(float64(q.X-pts[0].x), float64(q.Y-pts[0].y)) + math.Abs(float64(q.Z-pts[0].z)); d < best {
				best, g.Owner, g.TeamIndex = d, tr.Username, tr.TeamIndex
			}
		}
		r.Gadgets = append(r.Gadgets, g)
	}
	sort.Slice(r.Gadgets, func(i, j int) bool { return r.Gadgets[i].T < r.Gadgets[j].T })
	r.buildHoles(b, frames[len(frames)-1].end, elapsed, tracks, prepLen)
	r.buildBreaches(b, frames, runOf, posRun, elapsed, tracks, prepLen)
	r.buildUtility(b, frames, runOf, posRun, elapsed, kinds, gone, placed, onPanel, bodyOf)
	r.buildUses(b, frames, runOf, posRun, elapsed, kinds, gone, bodyIDs)
	for i := range droneIDs {
		r.Drones[i].Kind = droneKind(kinds[droneIDs[i]])
		// when it was shot: its removal record, or else the record a drone sends when it is hit, with nothing after it
		// but a few falling records (checked on Bank rounds: those drones never move again, parked ones end without it)
		if t, ok := gone[droneIDs[i]]; ok {
			r.Drones[i].End = t
		} else if o := drones[droneIDs[i]]; o != nil && o.hitT >= 0 && o.anyT-o.hitT <= 3 {
			r.Drones[i].End = o.hitT
		}
		// an operator's own drone is that operator's
		if op := droneOp[r.Drones[i].Kind]; op != "" {
			for _, p := range r.Header.Players {
				if operatorKey(p.Operator.String()) == op {
					r.Drones[i].Owner, r.Drones[i].TeamIndex = p.Username, p.TeamIndex
				}
			}
		}
	}
}

// buildHoles reads the marks bullets and melee leave on walls (a list after the frames: groups of 82-byte records, each
// group headed by the frame it happened in) and turns a bunch of marks on one wall panel into a hole: when it opened
// (the 4th mark), where, how high above the floor, and which way the wall runs.
func (r *Reader) buildHoles(b []byte, from int, elapsed func(uint32) float32, tracks []PlayerTrack, prepLen float64) {
	ones := []byte{0, 0, 0x80, 0x3f, 0, 0, 0x80, 0x3f, 0, 0, 0x80, 0x3f, 0, 0, 0x80, 0x3f}
	type mark struct {
		t, x, y, z, nx, ny float32
		panel              uint32
		grp                uint32 // how many marks came with it in one go (a shotgun shot is a group of about 8)
	}
	marks := []mark{}
	var seq, grp uint32
	for i := from; i < len(b); {
		k := bytes.Index(b[i:], ones)
		if k < 0 {
			break
		}
		p := i + k
		i = p + 16
		q := p - 16
		if q < 16 || p+40 > len(b) {
			continue
		}
		if cnt := binary.LittleEndian.Uint32(b[q-4:]); binary.LittleEndian.Uint32(b[q-8:]) == 0 && cnt >= 1 && cnt < 200 && binary.LittleEndian.Uint32(b[q-12:]) == cnt*82+8 {
			seq = binary.LittleEndian.Uint32(b[q-16:])
			grp = cnt
		}
		if seq == 0 || binary.LittleEndian.Uint32(b[q+4:]) == 0 {
			continue // a mark on a player or gadget, not on the map
		}
		f := func(o int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b[p+o:])) }
		x, y, z, nx, ny, nz := f(16), f(20), f(24), f(28), f(32), f(36)
		if x != x || y != y || z != z || math.Abs(float64(x)) > 500 || math.Abs(float64(y)) > 500 || math.Abs(float64(nz)) > 0.5 {
			continue // floors and ceilings are not walls
		}
		marks = append(marks, mark{elapsed(seq), x, y, z, nx, ny, binary.LittleEndian.Uint32(b[q:]), grp})
	}
	sort.SliceStable(marks, func(i, j int) bool { return marks[i].t < marks[j].t })
	type hole struct {
		ms    []mark
		panel uint32
	}
	hs := []*hole{}
	for _, m := range marks {
		var in *hole
		for _, h := range hs {
			if h.panel != m.panel {
				continue
			}
			var cx, cy, cz float32
			for _, o := range h.ms {
				cx, cy, cz = cx+o.x, cy+o.y, cz+o.z
			}
			n := float32(len(h.ms))
			if math.Hypot(float64(cx/n-m.x), float64(cy/n-m.y)) < 1.5 && math.Abs(float64(cz/n-m.z)) < 1.5 {
				in = h
				break
			}
		}
		if in == nil {
			in = &hole{panel: m.panel}
			hs = append(hs, in)
		}
		in.ms = append(in.ms, m)
	}
	r.Holes = make([]Hole, 0, len(hs))
	for _, h := range hs {
		if len(h.ms) < 4 {
			continue
		}
		var cx, cy, cz, nx, ny float32
		x0, x1, y0, y1, z0, z1 := float32(1e9), float32(-1e9), float32(1e9), float32(-1e9), float32(1e9), float32(-1e9)
		for _, o := range h.ms {
			cx, cy, cz, nx, ny = cx+o.x, cy+o.y, cz+o.z, nx+o.nx, ny+o.ny
			x0, x1 = min(x0, o.x), max(x1, o.x)
			y0, y1 = min(y0, o.y), max(y1, o.y)
			z0, z1 = min(z0, o.z), max(z1, o.z)
		}
		n := float32(len(h.ms))
		cx, cy, cz = cx/n, cy/n, cz/n
		// a wall is flat: most of its marks face the same way (furniture and corners scatter them)
		if nl := math.Hypot(float64(nx), float64(ny)); nl > 0 {
			same := 0
			for _, o := range h.ms {
				if (float64(o.nx)*float64(nx)+float64(o.ny)*float64(ny))/nl/math.Max(1e-6, math.Hypot(float64(o.nx), float64(o.ny))) > 0.82 {
					same++
				}
			}
			if float32(same) < 0.75*n {
				continue
			}
		}
		// the floor under it: the usual height of players standing within 4 m (and not above it)
		zs := []float64{}
		for _, tr := range tracks {
			for j := 0; j < len(tr.Points); j += 5 {
				q := tr.Points[j]
				if math.Hypot(float64(q.X-cx), float64(q.Y-cy)) < 4 && q.Z <= cz+0.3 && q.Z > cz-3 {
					zs = append(zs, float64(q.Z))
				}
			}
		}
		hgt := float32(math.NaN())
		if len(zs) >= 5 {
			sort.Float64s(zs)
			hgt = cz - float32(zs[len(zs)/2])
		}
		w := float32(math.Hypot(float64(x1-x0), float64(y1-y0)))
		kind := "hole"
		switch {
		case z1-z0 >= 1.0 && w >= 0.8:
			kind = "rotate"
		case hgt == hgt && hgt >= 1.1:
			kind = "head"
		case hgt == hgt && hgt <= 0.6:
			kind = "foot"
		}
		ho := Hole{T: h.ms[3].t, X: cx, Y: cy, Z: cz, W: max(w, 0.3), Kind: kind, N: len(h.ms), TeamIndex: -1}
		// pellets: marks that came in groups of 6 or more (shotgun shots); when it had two shots
		for _, o := range h.ms {
			if o.grp >= 6 {
				ho.Pellets++
				if ho.Pellets == 12 {
					ho.T2 = o.t
				}
			}
		}
		if hgt == hgt {
			ho.H = float32(math.Round(float64(hgt)*10) / 10)
		}
		ho.Angle = float32(math.Round(math.Atan2(float64(ny), float64(nx))*180/math.Pi + 90))
		// made during prep: the defenders'
		if prepLen > 0 && float64(ho.T) < prepLen {
			for ti, team := range r.Header.Teams {
				if team.Role == Defense {
					ho.TeamIndex = ti
				}
			}
		}
		r.Holes = append(r.Holes, ho)
	}
	sort.Slice(r.Holes, func(i, j int) bool { return r.Holes[i].T < r.Holes[j].T })
}

// Hole is an opening shot or hit into a wall: when it opened (seconds since prep start), its middle, its height above
// the floor, how wide it is, which way the wall runs, and head / foot / rotate / hole by its height and size.
type Hole struct {
	T         float32 `json:"t"`
	X         float32 `json:"x"`
	Y         float32 `json:"y"`
	Z         float32 `json:"z"`
	H         float32 `json:"h,omitempty"`
	W         float32 `json:"w"`
	Angle     float32 `json:"a"`
	Kind      string  `json:"kind"`
	N         int     `json:"n"`
	Pellets   int     `json:"pellets,omitempty"` // marks from shotgun shots
	T2        float32 `json:"t2,omitempty"`      // when the second shotgun shot hit it
	TeamIndex int     `json:"teamIndex"`
}

// buildBreaches reads the hits on breakable surfaces (soft walls, hatches): a record 0A 01 (or 03), five zero bytes, two
// 4-byte values, 06 00 00, then where it hit (x, y, z) and which way. Hits on one spot within a few seconds open one
// breach: three or more make a rotate, one or two a head or foot hole. Only hits with the damage rate of melee and
// shotguns (0.25 or more, checked over 172 rounds on 9 maps) count; rifle bullets leave tiny holes and are left out. Checked on Bank
// (100T v SR, round 1): a rotate on the Admin wall mid prep and head holes 1 s before the end of prep.
func (r *Reader) buildBreaches(b []byte, frames []frameRef, runOf []int, posRun int, elapsed func(uint32) float32, tracks []PlayerTrack, prepLen float64) {
	// each hit: where the shot came from (the shooter's eye), which way it went and how far (it carries on past the
	// wall it opens: the opening is where the line first crosses a breakable wall)
	type hit struct{ t, x, y, z, dx, dy, dz, d float32 }
	var hits []hit
	for fi, fr := range frames {
		if runOf[fi] != posRun {
			continue
		}
		for p := fr.start + 8 + 20; p+36 <= fr.end; p++ {
			if b[p-3] != 0x06 || b[p-2] != 0 || b[p-1] != 0 || b[p-18] != 0x0A || (b[p-17] != 1 && b[p-17] != 3) {
				continue
			}
			if b[p-16] != 0 || b[p-15] != 0 || b[p-14] != 0 || b[p-13] != 0 || b[p-12] != 0 {
				continue
			}
			// the damage rate: 0.25 or more for the hits that open a wall (pump shotguns and melee, about 0.7 s apart, and
			// charges); automatic and semi-automatic fire is 0.05 to 0.16 (0.07 to 0.17 s apart) and leaves tiny holes
			if dr := math.Float32frombits(binary.LittleEndian.Uint32(b[p-7:])); dr < 0.25 || dr > 1.5 {
				continue
			}
			x := math.Float32frombits(binary.LittleEndian.Uint32(b[p:]))
			y := math.Float32frombits(binary.LittleEndian.Uint32(b[p+4:]))
			z := math.Float32frombits(binary.LittleEndian.Uint32(b[p+8:]))
			if x != x || y != y || z != z || math.Abs(float64(x)) > 400 || math.Abs(float64(y)) > 400 || math.Abs(float64(z)) > 60 {
				continue
			}
			f := func(o int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b[p+o:])) }
			dx, dy, dz, d := f(16), f(20), f(24), f(32)
			if n := dx*dx + dy*dy + dz*dz; n < 0.9 || n > 1.1 || d != d || d < 0 || d > 100 {
				dx, dy, dz, d = 0, 0, 0, 0
			}
			hits = append(hits, hit{elapsed(fr.num), x, y, z, dx, dy, dz, d})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].t < hits[j].t })
	type group struct{ hs []hit }
	var gs []*group
	for _, h := range hits {
		var in *group
		for _, g := range gs {
			l := g.hs[len(g.hs)-1]
			var cx, cy float32
			for _, o := range g.hs {
				cx, cy = cx+o.x, cy+o.y
			}
			cx, cy = cx/float32(len(g.hs)), cy/float32(len(g.hs))
			if h.t-l.t <= 8 && math.Hypot(float64(h.x-cx), float64(h.y-cy)) < 1.8 && math.Abs(float64(h.z-l.z)) < 1.5 {
				in = g
				break
			}
		}
		if in == nil {
			in = &group{}
			gs = append(gs, in)
		}
		in.hs = append(in.hs, h)
	}
	r.Breaches = make([]Breach, 0, len(gs))
	for _, g := range gs {
		var cx, cy, cz float32
		for _, h := range g.hs {
			cx, cy, cz = cx+h.x, cy+h.y, cz+h.z
		}
		n := float32(len(g.hs))
		br := Breach{T: g.hs[0].t, End: g.hs[len(g.hs)-1].t, X: cx / n, Y: cy / n, Z: cz / n, N: len(g.hs), TeamIndex: -1}
		r2 := func(v float32, k float64) float32 { return float32(math.Round(float64(v)*k) / k) }
		for _, h := range g.hs {
			if h.d > 0 {
				br.Shots = append(br.Shots, [7]float32{r2(h.x, 100), r2(h.y, 100), r2(h.z, 100), r2(h.dx, 1000), r2(h.dy, 1000), r2(h.dz, 1000), r2(h.d, 100)})
			}
		}
		// height above the floor: the usual height of players standing within 4 m (not above it)
		zs := []float64{}
		for _, tr := range tracks {
			for j := 0; j < len(tr.Points); j += 5 {
				q := tr.Points[j]
				if math.Hypot(float64(q.X-br.X), float64(q.Y-br.Y)) < 4 && q.Z <= br.Z+0.3 && q.Z > br.Z-3 {
					zs = append(zs, float64(q.Z))
				}
			}
		}
		br.Kind = "hole"
		if len(zs) >= 5 {
			sort.Float64s(zs)
			br.H = float32(math.Round(float64(br.Z-float32(zs[len(zs)/2]))*10) / 10)
			if br.H >= 0.6 {
				br.Kind = "head"
			} else {
				br.Kind = "foot"
			}
		}
		if br.N >= 3 {
			br.Kind = "rotate"
		}
		if prepLen > 0 && float64(br.T) < prepLen {
			for ti, team := range r.Header.Teams {
				if team.Role == Defense {
					br.TeamIndex = ti
				}
			}
		}
		r.Breaches = append(r.Breaches, br)
	}
}

// Breach is an opening made in a breakable surface: when the first and last hit landed, where, how many hits, its
// height above the floor, and rotate / head / foot / hole.
type Breach struct {
	T         float32 `json:"t"`
	End       float32 `json:"end"`
	X         float32 `json:"x"`
	Y         float32 `json:"y"`
	Z         float32 `json:"z"`
	H         float32 `json:"h,omitempty"`
	N         int     `json:"n"`
	Kind      string  `json:"kind"`
	TeamIndex int     `json:"teamIndex"`
	// the shots that made it: x, y, z (shooter's eye), direction x, y, z and how far it went
	Shots [][7]float32 `json:"shots,omitempty"`
	By    string       `json:"by,omitempty"` // melee, hammer, shotgun or skeleton key
	Owner string       `json:"owner,omitempty"`
	// no soft wall took a hit then (a swing at a person, a barricade or a reinforcement)
	NoWall bool `json:"noWall,omitempty"`
}

var createMarker = []byte{0x61, 0x73, 0x85, 0xFE}
var removeMarker = []byte{0x63, 0x73, 0x85, 0xFE}

type spawnKind struct {
	n, a, b uint32
	item    uint64
}

// Gadget is a gadget put down or thrown somewhere: where it came to rest, when (seconds since prep start), what kind of
// object it is (142 gadget, 146 operator gadget, 150 deployable shield), its two codes, and who most likely put it there.
type Gadget struct {
	T         float32 `json:"t"`
	End       float32 `json:"end,omitempty"` // when it was destroyed or picked up, if it was
	T0        float32 `json:"t0,omitempty"`  // when and where it was thrown from, if it flew
	SX        float32 `json:"sx,omitempty"`
	SY        float32 `json:"sy,omitempty"`
	X         float32 `json:"x"`
	Y         float32 `json:"y"`
	Z         float32 `json:"z"`
	Kind      int     `json:"kind"`
	Code      string  `json:"code"`
	Code2     string  `json:"code2"`
	Item      string  `json:"item,omitempty"` // the game item id, hex
	Owner     string  `json:"owner,omitempty"`
	TeamIndex int     `json:"teamIndex"`
}

// Fixture is something put up on the map: a reinforced wall or hatch panel (about 2 m wide), where its base middle is,
// when it went up (seconds since prep start) and which way the wall runs (degrees in the map's x-y plane).
type Fixture struct {
	T     float32 `json:"t"`
	X     float32 `json:"x"`
	Y     float32 `json:"y"`
	Z     float32 `json:"z"`
	Angle float32 `json:"a"`
	End   float32 `json:"end,omitempty"` // when it was breached, if it was
	Hatch bool    `json:"hatch,omitempty"`
	// when it was opened with a hard breach, and with what
	Open   float32 `json:"open,omitempty"`
	OpenBy string  `json:"openBy,omitempty"`
	loose  bool
}

// added to a drone quaternion turn to get the way its camera faces (checked against driving direction)
var droneYawFix = 90.0
