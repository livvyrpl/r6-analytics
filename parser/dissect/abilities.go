package dissect

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Uses: when each player raised, threw, set off or switched on their gadget, for the 2D replay.
//
// Every gadget a player carries is an object (code 133B51F7 + the low three bytes of its game item id). Its state records
// (60 73 85 FE) say when it is brought up and let go: flags with 04 and 10 in the second byte, then 1 (up, with the
// player's body id) or 0 (let go). Abilities that put nothing on the map have their own objects (Vigil, Nøkk, Solis, IQ,
// Sledge...) or an action message in the later frames: the player's body id, 8 zero bytes, and the action's game id twice
// (with 80 on top). Which is which was matched to the operators over 204 pro rounds.

// Use is one gadget or ability used: by whom, from when until when. What is a game item id (hex) for a carried gadget,
// otherwise a name. X, Y, Z is set when what it acted on is somewhere else than the player.
type Use struct {
	What      string   `json:"what"`
	Owner     string   `json:"owner,omitempty"`
	TeamIndex int      `json:"teamIndex"`
	T         float32  `json:"t"`
	End       float32  `json:"end,omitempty"`
	Kind      string   `json:"kind"` // hold: a gadget in hand; on: switched on for a while; act: a moment; scan: something seen
	X         *float32 `json:"x,omitempty"`
	Y         *float32 `json:"y,omitempty"`
	Z         *float32 `json:"z,omitempty"`
}

// carried things that are not a loadout gadget, by their code
var holdKinds = map[uint32]string{
	0xE16646B2: "Logic Bomb", 0x4150C8B2: "RCE-Ratero Drone", 0xE0A334B2: "Detonator", 0x33C177B2: "Defuser",
	0x5392D0B2: "Soliton Radar", 0x6C5FDCB2: "Armor Panel", 0x6C5FDFB2: "Armor Panel", 0x6C5FE2B2: "Armor Panel", 0x6C5FE5B2: "Armor Panel",
}

// actions, by game id: the ones seen only with one operator
var actKinds = map[uint64]struct{ what, kind string }{
	0x17e4530a7b: {"EE-ONE-D Scan", "act"}, 0xdebc813d8: {"Adrenal Surge", "act"},
	0x2b26efaacc: {"Smart Glasses", "on"}, 0x2b26efaad3: {"Smart Glasses", "off"},
	0x5e3247cd54: {"DeathMARK", "act"}, 0x12ff7cb05a: {"Logic Bomb Call", "act"},
	0x6311e4939c: {"CCE Shock", "act"}, 0x9d0b6a421: {"Eyenox Scan", "act"},
	0x346a1d1bac: {"Garra Hook", "act"}, 0x346a1d1404: {"Garra Hook", "act"}, 0x318af8ef62: {"Garra Hook", "act"},
	0x605c3046b2: {"Pantheon Shell", "act"}, 0x605c306c8f: {"Pantheon Shell", "act"}, 0x605c306c88: {"Pantheon Shell", "act"},
}

var shieldOps = map[string]string{"BLACKBEARD": "H.U.L.L. Shield", "MONTAGNE": "Extendable Shield", "CLASH": "CCE Shield"}

func (r *Reader) buildUses(b []byte, frames []frameRef, runOf []int, posRun int, elapsed func(uint32) float32, kinds map[uint32]spawnKind, gone map[uint32]float32, bodyIDs map[string]uint32) {
	team := map[string]int{}
	opOf := map[string]string{}
	role := map[string]TeamRole{}
	for _, p := range r.Header.Players {
		team[p.Username] = p.TeamIndex
		opOf[p.Username] = operatorKey(p.Operator.String())
		if p.TeamIndex >= 0 && p.TeamIndex < len(r.Header.Teams) {
			role[p.Username] = r.Header.Teams[p.TeamIndex].Role
		}
	}
	nameOf := map[uint32]string{}
	for u, id := range bodyIDs {
		nameOf[id] = u
	}
	load := map[string][]string{}
	for _, l := range r.Loadouts {
		load[l.Username] = []string{strings.ToUpper(l.OpGadget), strings.ToUpper(l.SecGadget)}
	}
	uses := make([]Use, 0, 128)
	add := func(what, kind, who string, t float32) int {
		u := Use{What: what, Kind: kind, Owner: who, TeamIndex: -1, T: t}
		if i, ok := team[who]; ok {
			u.TeamIndex = i
		}
		uses = append(uses, u)
		return len(uses) - 1
	}
	// the player named in a record, in its first 48 bytes
	bodyIn := func(p, end int) string {
		if end > p+48 {
			end = p + 48
		}
		for i := p; i+4 <= end; i++ {
			if u, ok := nameOf[binary.LittleEndian.Uint32(b[i:])]; ok {
				return u
			}
		}
		return ""
	}
	// the one player on an operator: by what they carry (the replay can name the operator first picked), else by name
	solo := func(key string, items ...string) string {
		for _, p := range r.Header.Players {
			for _, g := range load[p.Username] {
				for _, it := range items {
					if g != "" && strings.HasSuffix(g, it) {
						return p.Username
					}
				}
			}
		}
		for _, p := range r.Header.Players {
			if opOf[p.Username] == key {
				return p.Username
			}
		}
		return ""
	}
	open := map[uint32]int{} // object -> its use still going
	last := map[uint32]float32{}
	ownOf := map[uint32]string{}
	stop := func(id uint32, t float32) {
		if i, ok := open[id]; ok {
			uses[i].End = t
			delete(open, id)
		}
	}
	pos := map[uint32][3]float32{}
	own := map[uint32][]TrackPoint{} // the operators' own drones
	type devKey struct{ id, dev uint32 }
	scan := map[devKey]int{}
	iq, solis, vigil, nokk := solo("IQ", "2D1BDB", "2D1BDA"), solo("SOLIS", "3A2832"), solo("VIGIL"), solo("NOKK")
	lastT := float32(0)
	for fi, fr := range frames {
		if runOf[fi] != posRun {
			continue
		}
		t := elapsed(fr.num)
		lastT = t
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
			if id8>>32 != 0 {
				continue
			}
			id := uint32(id8)
			kd, ok := kinds[id]
			if !ok {
				continue
			}
			n := int(binary.LittleEndian.Uint32(b[m-4:]))
			end := m + n
			if n < 6 || n > 60000 || end > len(b) {
				continue
			}
			f0, f1 := b[m+4], b[m+5]
			if f0&0x80 != 0 && (f1 <= 8 || f1 == 0x1f) && n >= 18 {
				x, y, z := f32at(b, m+6), f32at(b, m+10), f32at(b, m+14)
				if math.Abs(float64(x)) < 500 && math.Abs(float64(y)) < 500 && math.Abs(float64(z)) < 100 && !(math.Abs(float64(x)) < 3 && math.Abs(float64(y)) < 3) {
					pos[id] = [3]float32{x, y, z}
					if dk := droneKind(kd); dk != "" && dk != "Shock Drone" {
						if l := own[id]; len(l) == 0 || t-l[len(l)-1].T >= 0.15 {
							own[id] = append(l, TrackPoint{t, x, y, z, float32(math.NaN())})
						}
					}
				}
			}
			if f1 == 0x1f {
				continue
			}
			switch {
			case kd.n == 142 && kd.a == 0x3A283229: // Solis: 1 on, 2 off, 4 the cluster scan
				if f0 == 0x40 && n == 7 {
					switch f1 {
					case 1:
						stop(id, t)
						open[id] = add("SPEC-IO Electro-Sensor", "on", solis, t)
					case 2:
						stop(id, t)
					case 4:
						add("Electro-Sensor Scan", "act", solis, t)
					}
				}
			case kd.n == 150 && kd.a == 0xD56BD92E: // Vigil
				if f0&0x40 != 0 && f1 == 8 && n >= 9 {
					stop(id, t)
					if b[m+8] == 1 {
						open[id] = add("ERC-7 Cloak", "on", vigil, t)
					}
				}
			case kd.n == 154 && kd.b == 0x7EEAE04C: // Nøkk: a stream of records while it runs
				if f0&0x08 != 0 && (f1&0x04 != 0 || f0 == 0x28 && f1 == 1) {
					if _, on := open[id]; on && t-last[id] > 1 {
						stop(id, last[id])
					}
					if _, on := open[id]; !on && (f1 == 5 || f1 == 1) {
						open[id] = add("HEL Presence Reduction", "on", nokk, t)
					}
					last[id] = t
				}
			case kd.n == 142 && kd.a == 0x2D1FB7F7, kd.n == 146 && kd.b == 0x161EFD85, kd.n == 150 && kd.a == 0x133B51F7 && kd.b == 0x637E76B2 && f1 == 0x10:
				// a hammer swing, a flash, a shield brought up: 10 01 00000000 body
				if f0&0x80 != 0 && f1 == 0x10 && n >= 15 && b[m+6] == 1 && binary.LittleEndian.Uint32(b[m+7:]) == 0 {
					who := nameOf[binary.LittleEndian.Uint32(b[m+11:])]
					what := map[uint32]string{142: "Breaching Hammer", 146: "Flash Shield", 150: shieldOps[opOf[who]]}[kd.n]
					if l, had := last[id]; who != "" && what != "" && (!had || t-l > 0.8) {
						add(what, "act", who, t)
						last[id] = t
					}
				}
			case kd.n == 142 && kd.a == 0x2D1BDBAF: // IQ: devices coming into sight (08) and leaving it (10)
				if f0 != 0x40 {
					continue
				}
				p := m + 6
				for _, bit := range []byte{0x08, 0x10} {
					if f1&bit == 0 || p >= end {
						continue
					}
					c := int(b[p])
					p++
					for j := 0; j < c && j < 20 && p+8 <= end; j, p = j+1, p+8 {
						dev := binary.LittleEndian.Uint64(b[p:])
						if dev>>32 != 0 {
							continue
						}
						key := devKey{id, uint32(dev)}
						at, had := scan[key]
						if bit == 0x10 {
							if had {
								uses[at].End = t
							}
							continue
						}
						if had && t-uses[at].End < 2.5 { // the same device again within a moment is the same look
							uses[at].End = t + 1
							continue
						}
						if q, ok := pos[uint32(dev)]; ok {
							at = add("Electronics Detector", "scan", iq, t)
							x, y, z := q[0], q[1], q[2]
							uses[at].X, uses[at].Y, uses[at].Z, uses[at].End = &x, &y, &z, t+1
							scan[key] = at
						}
					}
				}
			case kd.a == 0x133B51F7:
				if f1&0x10 == 0 || f1&0x01 != 0 {
					continue
				}
				if f1&0x04 == 0 {
					// put away
					if f0&0xC0 != 0 && f1 == 0x10 && n >= 11 && b[m+6] == 1 && b[m+7] == 2 {
						stop(id, t)
					}
					continue
				}
				p := m + 6
				if f1&0x02 != 0 {
					p += 16
				}
				if p >= end {
					continue
				}
				if b[p] == 0 {
					stop(id, t)
					continue
				}
				if b[p] != 1 {
					continue
				}
				who := bodyIn(p, end)
				if who == "" {
					who = ownOf[id]
				}
				if who == "" {
					continue
				}
				ownOf[id] = who
				what := holdKinds[kd.b]
				suf := fmt.Sprintf("%06X", kd.b>>8)
				for _, g := range load[who] {
					if g != "" && strings.HasSuffix(g, suf) {
						what = g
					}
				}
				if what == "" && role[who] == Defense {
					switch {
					case kd.b>>24 == 0x70 || kd.b>>8 == 0x09105A:
						what = "Reinforcement"
					case kd.b>>16 == 0x0910:
						what = "Barricade"
					}
				}
				if what == "" {
					continue
				}
				stop(id, t)
				open[id] = add(what, "hold", who, t)
			}
		}
	}
	for id, i := range open {
		if e, ok := gone[id]; ok && e > uses[i].T {
			uses[i].End = e
		} else if l, ok := last[id]; ok && l > uses[i].T {
			uses[i].End = l
		}
	}
	// actions
	on := map[string]int{}
	lastAct := map[string]float32{}
	for fi, fr := range frames {
		if runOf[fi] == posRun {
			continue
		}
		t := elapsed(fr.num)
		for i := fr.start + 48; i+24 <= fr.end; i++ {
			if b[i+7] != 0x80 || b[i+15] != 0x80 || b[i+6] != 0 || b[i+5] != 0 {
				continue
			}
			id := binary.LittleEndian.Uint64(b[i:]) & 0xFFFFFFFFFF
			if binary.LittleEndian.Uint64(b[i+8:])&0xFFFFFFFFFF != id {
				continue
			}
			src := binary.LittleEndian.Uint32(b[i-12:])
			a, ok := actKinds[id]
			who := nameOf[src]
			if !ok || who == "" {
				continue
			}
			key := a.what + who
			switch a.kind {
			case "on":
				if j, up := on[key]; up {
					uses[j].End = uses[j].T + 10
				}
				on[key] = add(a.what, "on", who, t)
			case "off":
				if j, up := on[key]; up {
					uses[j].End = t
					delete(on, key)
				}
			default:
				if l, ok := lastAct[key]; ok && t-l < 1.2 {
					lastAct[key] = t
					continue
				}
				lastAct[key] = t
				add(a.what, "act", who, t)
			}
		}
	}
	for _, j := range on {
		uses[j].End = uses[j].T + 10 // how long the glasses stay on by themselves
	}
	for i := range uses {
		u := &uses[i]
		if u.What == "HEL Presence Reduction" && (u.End == 0 || u.End > u.T+14) {
			u.End = u.T + 12
		}
		if u.What == "Smart Glasses" && u.End > u.T+10.5 {
			u.End = u.T + 10
		}
		if u.Kind != "act" && u.End == 0 {
			u.End = lastT
		}
	}
	own2 := make([]DroneTrack, 0, 4)
	for id, l := range own {
		path := 0.0
		for i := 1; i < len(l); i++ {
			path += math.Hypot(float64(l[i].X-l[i-1].X), float64(l[i].Y-l[i-1].Y))
		}
		if path < 2 {
			continue
		}
		if e, ok := gone[id]; ok && e > l[len(l)-1].T {
			q := l[len(l)-1]
			q.T = e
			l = append(l, q)
		} else if !ok && droneKind(kinds[id]) == "Yokai" {
			q := l[len(l)-1]
			q.T = lastT
			l = append(l, q)
		}
		k := droneKind(kinds[id])
		who := solo(droneOp[k])
		if k == "RCE-Ratero" {
			who = solo("FLORES", "4B14E2")
		}
		d := DroneTrack{Owner: who, TeamIndex: -1, Kind: k, Points: l}
		if ti, ok := team[who]; ok {
			d.TeamIndex = ti
		}
		own2 = append(own2, d)
	}
	sort.Slice(own2, func(i, j int) bool { return own2[i].Points[0].T < own2[j].Points[0].T })
	yk := 0
	sort.SliceStable(own2, func(i, j int) bool { return len(own2[i].Points) > len(own2[j].Points) })
	keep := own2[:0]
	for _, d := range own2 {
		if d.Kind == "Yokai" {
			if yk++; yk > 2 {
				continue
			}
		}
		keep = append(keep, d)
	}
	sort.SliceStable(keep, func(i, j int) bool { return keep[i].Points[0].T < keep[j].Points[0].T })
	r.Drones = append(r.Drones, keep...)
	sort.SliceStable(uses, func(i, j int) bool {
		if uses[i].T != uses[j].T {
			return uses[i].T < uses[j].T
		}
		return uses[i].What+uses[i].Owner < uses[j].What+uses[j].Owner
	})
	r.Uses = uses
}
