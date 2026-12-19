package dissect

import (
	"bytes"
	"encoding/binary"
)

// Ban is one operator that is banned in this round. Both teams' bans are in every round's file: two each
// in rounds 1 to 3, three each in rounds 4 to 6, and again from round 7. Overtime uses the same bans.
type Ban struct {
	Team     int      `json:"team"` // 0 or 1, the team that banned it. A team bans the operators it plays against
	Operator string   `json:"operator"`
	Role     TeamRole `json:"role"`
}

type banOp struct {
	name string
	role TeamRole
}

// operators by the portrait the ban list shows them with. Alibi, Oryx and Thunderbird were in none of the replays this
// was made from: their ids follow the same steps as the operators added around them.
var banPortraits = map[uint64]banOp{
	104189662032: {"Alibi", Defense},
	104189664051: {"Iana", Attack},
	104189664116: {"Oryx", Defense},
	288200867338: {"Thunderbird", Defense},
	288200867431: {"Osa", Attack},
	104189664403: {"Ace", Attack},
	104189663516: {"Amaru", Attack},
	104189664665: {"Aruni", Defense},
	27880706723:  {"Ash", Attack},
	378305072064: {"Azami", Defense},
	27880706734:  {"Bandit", Defense},
	27880747285:  {"Blackbeard", Attack},
	27880706745:  {"Blitz", Attack},
	288200866808: {"Brava", Attack},
	27880839652:  {"Buck", Attack},
	34075810152:  {"Capitao", Attack},
	27880706756:  {"Castle", Defense},
	104189662241: {"Clash", Defense},
	374667786359: {"Deimos", Attack},
	424122422946: {"Denari", Defense},
	39149215649:  {"Dokkaebi", Attack},
	39149215397:  {"Echo", Defense},
	39149215613:  {"Ela", Defense},
	288200867326: {"Fenrir", Defense},
	104189661978: {"Finka", Attack},
	328397386983: {"Flores", Attack},
	27880706776:  {"Fuze", Attack},
	27880706788:  {"Glaz", Attack},
	104189663659: {"Goyo", Defense},
	174977498146: {"Gridlock", Attack},
	374667788040: {"Grim", Attack},
	39149215361:  {"Hibana", Attack},
	27880706800:  {"IQ", Attack},
	39149215433:  {"Jackal", Attack},
	27880706811:  {"Jager", Defense},
	161289666206: {"Kaid", Defense},
	104189663933: {"Kali", Attack},
	39149215541:  {"Lesion", Defense},
	104189661822: {"Lion", Attack},
	104189662136: {"Maestro", Defense},
	104189662397: {"Maverick", Attack},
	104189664234: {"Melusi", Defense},
	39149215469:  {"Mira", Defense},
	27880706833:  {"Montagne", Attack},
	174977498152: {"Mozzie", Defense},
	27880706844:  {"Mute", Defense},
	104189663037: {"Nokk", Attack},
	161289666212: {"Nomad", Attack},
	456757348567: {"Noor", Defense},
	27880706855:  {"Pulse", Defense},
	395943091067: {"Ram", Attack},
	386098331878: {"Rauora", Attack},
	384797789368: {"Sens", Attack},
	409899350358: {"Sentry", Defense},
	386098331668: {"Skopos", Defense},
	27880706888:  {"Sledge", Attack},
	27880743670:  {"Smoke", Defense},
	433090053400: {"SolidSnake", Attack},
	374667788145: {"Solis", Defense},
	409899350418: {"Striker", Attack},
	291437347636: {"Tachanka", Defense},
	27880706910:  {"Thatcher", Attack},
	27880706920:  {"Thermite", Attack},
	288200867539: {"Thorn", Defense},
	288200867536: {"Tubarao", Defense},
	27880706932:  {"Twitch", Attack},
	27880747293:  {"Valkyrie", Defense},
	39149215685:  {"Vigil", Defense},
	104189663764: {"Wamai", Defense},
	104189662868: {"Warden", Defense},
	39149215505:  {"Ying", Attack},
	291191151574: {"Zero", Attack},
	39149215577:  {"Zofia", Attack},
}

var (
	// the two ban lists of the pick screen: the first is team 0's bans, the second is team 1's
	banLists = [2][]byte{{0x1E, 0x56, 0x1E, 0x4C, 0x23}, {0x1E, 0xE6, 0x37, 0x2C, 0x1E}}
	banOpen  = []byte{0xD7, 0xC5, 0xD0, 0x2E}
	// a filled slot, then the portrait shown in it. The picked operators use the same kind of slot, outside these lists.
	banSlot     = []byte{0x22, 0xB3, 0x6F, 0x6A, 0x4A, 0x01}
	banPortrait = []byte{0x22, 0x21, 0x13, 0xA4, 0x79, 0x08}
)

// Start is the beginning of the replay's data, where the ban lists are. Take it before Read, which frees the data.
func (r *Reader) Start() []byte {
	return r.b[:min(len(r.b), 400000)]
}

// FindBans reads the ban lists, which sit just after the players near the start of the data (see Start).
// unknown holds the portraits of banned operators that are not in the table.
func FindBans(b []byte) (bans []Ban, unknown []uint64) {
	for team, list := range banLists {
		seen := map[uint64]bool{}
		// each entry: the list, its place (4 bytes), the slot's object id (8 bytes), then a tag that changes with the season
		for at := 0; ; {
			k := bytes.Index(b[at:], list)
			if k < 0 {
				break
			}
			at += k + len(list)
			if at+16 > len(b) || binary.LittleEndian.Uint32(b[at:]) > 9 {
				continue
			}
			open := append(append([]byte{0x1B}, b[at+4:at+12]...), banOpen...)
			o := bytes.Index(b, open)
			if o < 0 {
				continue
			}
			slot := b[o+len(open) : min(len(b), o+len(open)+200)]
			j := bytes.Index(slot, banSlot)
			if j < 0 {
				continue
			}
			p := slot[j+len(banSlot):]
			if len(p) < 15 || !bytes.Equal(p[1:7], banPortrait) {
				continue
			}
			id := binary.LittleEndian.Uint64(p[7:])
			if id == 0 || id == 0xFFFFFFFFFFFFFFFF || seen[id] {
				continue
			}
			seen[id] = true
			if op, ok := banPortraits[id]; ok {
				bans = append(bans, Ban{Team: team, Operator: op.name, Role: op.role})
			} else {
				unknown = append(unknown, id)
			}
		}
	}
	return bans, unknown
}
