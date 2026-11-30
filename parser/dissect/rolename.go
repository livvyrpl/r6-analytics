package dissect

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// operatorKey folds an operator name to plain capital letters (JÄGER, CAPITÃO, SOLID SNAKE and NØKK become JAGER,
// CAPITAO, SOLIDSNAKE and NOKK) so the header's role names can be matched to operators.
func operatorKey(s string) string {
	s = strings.ToUpper(s)
	s = strings.NewReplacer("Ä", "A", "Ã", "A", "Á", "A", "À", "A", "Â", "A", "Ø", "O", "Ö", "O", "Ó", "O", "É", "E", "È", "E", "Ç", "C", "Ü", "U", "Í", "I").Replace(s)
	var b strings.Builder
	for _, c := range s {
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// operatorsFromRoleNames sets each player's operator from the header's role name when it names a known operator.
// In recent replays the attackers' operator field keeps the one picked first in prep (the swap records are not
// read), while the role name is the operator actually played (checked against the gadgets each player carried).
func (r *Reader) operatorsFromRoleNames() {
	byKey := map[string]Operator{}
	for op, name := range _Operator_map {
		byKey[operatorKey(name)] = op
	}
	for i, p := range r.Header.Players {
		if p.RoleName == "" {
			continue
		}
		if op, ok := byKey[operatorKey(p.RoleName)]; ok {
			r.Header.Players[i].Operator = op
		}
	}
}

// Loadout is what a player carries: the game item ids (hex) of their operator gadget and secondary gadget.
type Loadout struct {
	Username  string `json:"username"`
	OpGadget  string `json:"opGadget,omitempty"`
	SecGadget string `json:"secGadget,omitempty"`
	Primary   string `json:"primary,omitempty"`
	Secondary string `json:"secondary,omitempty"`
}

// readLoadouts finds the loadout records near the start of the replay: [item id u64][slot u32][kind u32], the slot being
// a hash of its name (PrimaryWeapon, SecondaryWeapon, MeleeWeapon, Reinforcement, SecondaryGadget, OperatorGadget). Each
// player's records come together (16 to 100 bytes apart), in the header's player order; the next player's set starts
// after a gap of more than 200 bytes (or with a slot seen again).
func (r *Reader) readLoadouts(b []byte) {
	const (
		slotPrimary   uint32 = 3268402276
		slotMelee     uint32 = 1696241262
		slotReinf     uint32 = 2606078005
		slotSecondary uint32 = 1893246388
		slotSecGadget uint32 = 2947831256
		slotOpGadget  uint32 = 497232904
	)
	known := map[uint32]bool{slotPrimary: true, slotMelee: true, slotReinf: true, slotSecondary: true, slotSecGadget: true, slotOpGadget: true}
	lim := len(b) / 4
	type rec struct {
		id   uint64
		slot uint32
	}
	groups := [][]rec{}
	var cur []rec
	seen := map[uint32]bool{}
	last := -1000
	for off := 0; off+16 <= lim; off++ {
		s := binary.LittleEndian.Uint32(b[off+8:])
		if !known[s] {
			continue
		}
		id := binary.LittleEndian.Uint64(b[off:])
		c := binary.LittleEndian.Uint32(b[off+12:])
		if id == 0 || id>>40 != 0 || (id>>32)&0xFF == 0 || (c != 0x0A && c != 0x03) {
			continue
		}
		// a new player: a gap of more than 200 bytes since the last record, or a slot seen again
		if off-last > 200 || seen[s] {
			if len(cur) > 0 {
				groups = append(groups, cur)
			}
			cur, seen = nil, map[uint32]bool{}
		}
		cur = append(cur, rec{id, s})
		seen[s] = true
		last = off
	}
	if len(cur) > 0 {
		groups = append(groups, cur)
	}
	if len(groups) != len(r.Header.Players) {
		return
	}
	r.Loadouts = make([]Loadout, 0, len(groups))
	for i, gr := range groups {
		lo := Loadout{Username: r.Header.Players[i].Username}
		for _, x := range gr {
			h := fmt.Sprintf("%X", x.id)
			switch x.slot {
			case slotOpGadget:
				lo.OpGadget = h
			case slotSecGadget:
				lo.SecGadget = h
			case slotPrimary:
				lo.Primary = h
			case slotSecondary:
				lo.Secondary = h
			}
		}
		r.Loadouts = append(r.Loadouts, lo)
	}
}
