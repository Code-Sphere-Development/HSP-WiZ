package main

import (
	"slices"
	"strconv"
)

// scene is one built-in WiZ light mode (sceneId of setPilot).
type scene struct {
	ID     int
	De, En string
}

// scenes are the known sceneIds with their names. 0 means "no scene" and is
// only ever reported. The table follows what the WiZ app and the community
// documentation list; ids a bulb reports that are not in it are shown raw.
var scenes = []scene{
	{0, "Keine", "None"},
	{1, "Ozean", "Ocean"}, {2, "Romantik", "Romance"}, {3, "Sonnenuntergang", "Sunset"}, {4, "Party", "Party"},
	{5, "Kamin", "Fireplace"}, {6, "Gemütlich", "Cozy"}, {7, "Wald", "Forest"}, {8, "Pastellfarben", "Pastel colors"},
	{9, "Aufwachen", "Wake up"}, {10, "Schlafenszeit", "Bedtime"}, {11, "Warmweiß", "Warm white"},
	{12, "Tageslicht", "Daylight"}, {13, "Kaltweiß", "Cool white"}, {14, "Nachtlicht", "Night light"},
	{15, "Fokus", "Focus"}, {16, "Entspannen", "Relax"}, {17, "Echte Farben", "True colors"},
	{18, "Fernsehen", "TV time"}, {19, "Pflanzenwachstum", "Plantgrowth"}, {20, "Frühling", "Spring"},
	{21, "Sommer", "Summer"}, {22, "Herbst", "Fall"}, {23, "Tiefsee", "Deep dive"}, {24, "Dschungel", "Jungle"},
	{25, "Mojito", "Mojito"}, {26, "Club", "Club"}, {27, "Weihnachten", "Christmas"}, {28, "Halloween", "Halloween"},
	{29, "Kerzenlicht", "Candlelight"}, {30, "Goldweiß", "Golden white"}, {31, "Puls", "Pulse"},
	{32, "Steampunk", "Steampunk"}, {33, "Diwali", "Diwali"}, {34, "Weiß", "White"}, {35, "Alarm", "Alarm"},
	{36, "Verschneiter Himmel", "Snowy sky"},
	{1000, "Rhythmus", "Rhythm"},
}

// Scenes a bulb type can show (assumed from community documentation; a bulb
// that rejects a scene answers with an error that is shown to the user).
var (
	tunableScenes  = []int{6, 9, 10, 11, 12, 13, 14, 15, 16, 18, 29, 30, 31, 32}
	dimmableScenes = []int{9, 10, 14, 29, 31, 34}
)

// sceneIDs returns the selectable scene ids for a bulb with these features.
func sceneIDs(f features) []int {
	switch {
	case f.color:
		var ids []int
		for _, s := range scenes {
			if s.ID >= 1 && s.ID <= 36 {
				ids = append(ids, s.ID)
			}
		}
		return ids
	case f.tunable:
		return tunableScenes
	default:
		return dimmableScenes
	}
}

// sceneOptions are the raw select options (the ids as text).
func sceneOptions(f features) []string {
	ids := sceneIDs(f)
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = strconv.Itoa(id)
	}
	return out
}

// sceneLabels maps every raw value (id as text) to its name in the locale.
func sceneLabels(locale string) map[string]string {
	en := normalizeLocale(locale) == "en"
	out := make(map[string]string, len(scenes))
	for _, s := range scenes {
		if en {
			out[strconv.Itoa(s.ID)] = s.En
		} else {
			out[strconv.Itoa(s.ID)] = s.De
		}
	}
	return out
}

// validScene reports whether id may be set on a bulb with these features.
func validScene(id int, f features) bool { return slices.Contains(sceneIDs(f), id) }
