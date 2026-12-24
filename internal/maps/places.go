package maps

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"gitlab.com/niharokz/kronos/internal/store"
)

// placesFile is location.md as read: its bytes, records and the list's item indent.
type placesFile struct {
	raw    []byte
	places []Place
	indent string // "" for "- name:" rows (Kshan's style), "  " for indented rows
	fixKey int    // line of "locations: []" / "locations:" (null) to rewrite before appending, else 0
}

// readPlaces loads location.md for appending; a missing file is an empty list.
func readPlaces(path string) (*placesFile, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &placesFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	root, err := store.ParseMapping(raw, "location.md")
	if err != nil {
		return nil, err
	}
	pf := &placesFile{raw: raw}
	if len(root.Content) == 0 {
		return pf, nil
	}
	last := root.Content[len(root.Content)-2]
	if !store.Has(root, "locations") || last.Value != "locations" {
		return nil, fmt.Errorf("location.md: 'locations' must be the last key so new places can be appended safely")
	}
	seq := store.Get(root, "locations")
	switch {
	case store.IsNull(seq) || (seq.Kind == yaml.SequenceNode && len(seq.Content) == 0):
		pf.fixKey = last.Line
	case seq.Kind != yaml.SequenceNode || seq.Style&yaml.FlowStyle != 0:
		return nil, fmt.Errorf("location.md: 'locations' must be a block list (one '- name:' row per place)")
	}
	recs, err := store.RecordList(seq, "location.md", "locations")
	if err != nil {
		return nil, err
	}
	for _, r := range recs {
		p := Place{Name: store.Field(r, "name"), Type: store.Field(r, "type")}
		lat, e1 := strconv.ParseFloat(store.Field(r, "lat"), 64)
		lon, e2 := strconv.ParseFloat(store.Field(r, "lon"), 64)
		p.Lat, p.Lon, p.HasCoord = lat, lon, e1 == nil && e2 == nil
		p.Address, p.URL, p.Note = store.Field(r, "address"), store.Field(r, "url"), store.Field(r, "note")
		pf.places = append(pf.places, p)
	}
	if m := itemIndent.FindSubmatch(raw[lineOffset(raw, last.Line):]); m != nil {
		pf.indent = string(m[1])
	}
	return pf, nil
}

var itemIndent = regexp.MustCompile(`(?m)^([ ]*)- `)

// known reports whether a place with the same name lies within dedupeM metres.
func known(list []Place, p Place, dedupeM float64) bool {
	for _, q := range list {
		if !strings.EqualFold(strings.TrimSpace(q.Name), strings.TrimSpace(p.Name)) {
			continue
		}
		if !q.HasCoord || !p.HasCoord || distance(q, p) <= dedupeM {
			return true
		}
	}
	return false
}

// distance in metres (haversine).
func distance(a, b Place) float64 {
	const r = 6371000.0
	la1, la2 := a.Lat*math.Pi/180, b.Lat*math.Pi/180
	dla, dlo := la2-la1, (b.Lon-a.Lon)*math.Pi/180
	h := math.Sin(dla/2)*math.Sin(dla/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dlo/2)*math.Sin(dlo/2)
	return 2 * r * math.Asin(math.Sqrt(h))
}

// withAppended returns location.md with the new places added at the end, every existing line as it was.
func (pf *placesFile) withAppended(add []Place, added string) ([]byte, error) {
	var b strings.Builder
	raw := string(pf.raw)
	if pf.fixKey > 0 {
		lines := strings.SplitAfter(raw, "\n")
		lines[pf.fixKey-1] = "locations:\n"
		raw = strings.Join(lines, "")
	}
	if raw == "" {
		raw = "locations:\n"
	}
	b.WriteString(raw)
	if !strings.HasSuffix(raw, "\n") {
		b.WriteString("\n")
	}
	for _, p := range add {
		rec, err := placeYAML(p, added)
		if err != nil {
			return nil, err
		}
		for i, line := range strings.Split(strings.TrimRight(rec, "\n"), "\n") {
			if i == 0 {
				b.WriteString(pf.indent + "- " + line + "\n")
			} else {
				b.WriteString(pf.indent + "  " + line + "\n")
			}
		}
	}
	out := []byte(b.String())
	root, err := store.ParseMapping(out, "location.md")
	if err != nil {
		return nil, fmt.Errorf("appending would break location.md: %v", err)
	}
	recs, err := store.RecordList(store.Get(root, "locations"), "location.md", "locations")
	if err != nil || len(recs) != len(pf.places)+len(add) {
		return nil, fmt.Errorf("appending would break location.md (got %d places, want %d)", len(recs), len(pf.places)+len(add))
	}
	return out, nil
}

// placeYAML renders one place in location.md's field order, PyYAML-safe, without an id.
func placeYAML(p Place, added string) (string, error) {
	m := store.NewMapping()
	store.Set(m, "name", store.Text(p.Name))
	if p.Type != "" {
		store.Set(m, "type", store.Text(p.Type))
	}
	store.Set(m, "lat", store.Number(coord(p.Lat)))
	store.Set(m, "lon", store.Number(coord(p.Lon)))
	if p.Address != "" {
		store.Set(m, "address", store.Text(p.Address))
	}
	if p.URL != "" {
		store.Set(m, "url", store.Text(p.URL))
	}
	if p.Note != "" {
		store.Set(m, "note", store.Text(p.Note))
	}
	store.Set(m, "added", store.Quoted(added))
	out, err := store.Encode(m)
	return string(out), err
}

// coord is a coordinate rounded to 6 decimals (~10 cm), without trailing zeros.
func coord(f float64) string {
	s := strconv.FormatFloat(math.Round(f*1e6)/1e6, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// lineOffset is the byte offset where 1-based line n starts.
func lineOffset(raw []byte, n int) int {
	off := 0
	for i := 1; i < n && off < len(raw); i++ {
		j := strings.IndexByte(string(raw[off:]), '\n')
		if j < 0 {
			return len(raw)
		}
		off += j + 1
	}
	return off
}

// readIfExists returns a file's text, or "" when missing.
func readIfExists(path string) (string, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	return string(b), err
}
