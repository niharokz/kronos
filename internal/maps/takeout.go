package maps

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Place is one saved place from Takeout (or location.md).
type Place struct {
	Name     string
	Type     string
	Lat, Lon float64
	HasCoord bool
	Address  string
	URL      string
	Note     string
}

// maxZipEntry bounds what is read from one Takeout zip entry.
const maxZipEntry = 64 << 20

// readTakeout parses one dropped file by its extension; list is the CSV's list name.
func readTakeout(name string, data []byte, types map[string]string) ([]Place, error) {
	switch strings.ToLower(path.Ext(name)) {
	case ".json", ".geojson":
		return parseGeoJSON(data, typeFor("Saved Places", types))
	case ".csv":
		list := strings.TrimSuffix(path.Base(name), path.Ext(name))
		return parseListCSV(data, typeFor(list, types))
	case ".zip":
		return readZip(data, types)
	}
	return nil, fmt.Errorf("not a Takeout file (want .zip, .json or .csv)")
}

// readZip reads every Saved Places JSON and list CSV inside a Takeout zip.
func readZip(data []byte, types map[string]string) ([]Place, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("zip: %w", err)
	}
	var out []Place
	found := false
	for _, f := range zr.File {
		lower := strings.ToLower(f.Name)
		isPlaces := strings.HasSuffix(lower, ".json") && (strings.Contains(lower, "saved places") || strings.Contains(lower, "maps (your places)"))
		isList := strings.HasSuffix(lower, ".csv") && strings.Contains(lower, "/saved/")
		if f.FileInfo().IsDir() || (!isPlaces && !isList) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		body, err := io.ReadAll(io.LimitReader(rc, maxZipEntry))
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		places, err := readTakeout(path.Base(f.Name), body, types)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		out, found = append(out, places...), true
	}
	if !found {
		return nil, fmt.Errorf("no Saved Places.json or Saved/*.csv inside (export Maps (your places) and Saved)")
	}
	return out, nil
}

// parseGeoJSON reads Takeout's "Saved Places.json" (current and older property names).
func parseGeoJSON(data []byte, typ string) ([]Place, error) {
	var fc struct {
		Features []struct {
			Geometry struct {
				Coordinates []float64 `json:"coordinates"`
			} `json:"geometry"`
			Properties map[string]any `json:"properties"`
		} `json:"features"`
	}
	if err := json.Unmarshal(data, &fc); err != nil {
		return nil, fmt.Errorf("not GeoJSON: %w", err)
	}
	var out []Place
	for _, f := range fc.Features {
		p := Place{Type: typ}
		props := f.Properties
		loc, _ := props["location"].(map[string]any)
		old, _ := props["Location"].(map[string]any)
		p.Name = firstStr(str(loc, "name"), str(props, "Title"), str(old, "Business Name"))
		p.Address = firstStr(str(loc, "address"), str(old, "Address"))
		p.URL = firstStr(str(props, "google_maps_url"), str(props, "Google Maps URL"))
		p.Note = str(props, "Comment")
		if c := f.Geometry.Coordinates; len(c) >= 2 && !(c[0] == 0 && c[1] == 0) {
			p.Lon, p.Lat, p.HasCoord = c[0], c[1], true
		} else if geo, _ := old["Geo Coordinates"].(map[string]any); geo != nil {
			p.Lat, p.Lon, p.HasCoord = num(geo["Latitude"]), num(geo["Longitude"]), true
		}
		if !p.HasCoord {
			p.Lat, p.Lon, p.HasCoord = coordsFromURL(p.URL)
		}
		if p.HasCoord && !validCoord(p.Lat, p.Lon) {
			p.HasCoord = false
		}
		if p.Name == "" {
			p.Name, _, _ = strings.Cut(p.Address, ",")
		}
		if p.Name = strings.TrimSpace(p.Name); p.Name != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

// parseListCSV reads one Takeout list (columns Title, Note, URL, …; header names any case).
func parseListCSV(data []byte, typ string) ([]Place, error) {
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("csv: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	ti, ok := col["title"]
	if !ok {
		return nil, fmt.Errorf("csv: no Title column")
	}
	get := func(row []string, name string) string {
		if i, ok := col[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	var out []Place
	for _, row := range rows[1:] {
		if ti >= len(row) || strings.TrimSpace(row[ti]) == "" {
			continue
		}
		p := Place{Name: strings.TrimSpace(row[ti]), Type: typ, URL: get(row, "url"), Note: firstStr(get(row, "note"), get(row, "comment"))}
		p.Lat, p.Lon, p.HasCoord = coordsFromURL(p.URL)
		out = append(out, p)
	}
	return out, nil
}

var urlCoords = []*regexp.Regexp{
	regexp.MustCompile(`!3d(-?\d{1,3}\.\d+)!4d(-?\d{1,3}\.\d+)`),
	regexp.MustCompile(`@(-?\d{1,3}\.\d+),(-?\d{1,3}\.\d+)`),
	regexp.MustCompile(`[?&](?:q|query|ll|destination|center)=(-?\d{1,3}\.\d+),\s*\+?(-?\d{1,3}\.\d+)`),
	regexp.MustCompile(`/(?:search|place|dir)/(-?\d{1,3}\.\d+),\+?(-?\d{1,3}\.\d+)`),
}

// coordsFromURL finds latitude and longitude in a Google Maps link, if it carries them.
func coordsFromURL(raw string) (float64, float64, bool) {
	if raw == "" {
		return 0, 0, false
	}
	s := raw
	if u, err := url.QueryUnescape(raw); err == nil {
		s = u
	}
	for _, re := range urlCoords {
		if m := re.FindStringSubmatch(s); m != nil {
			lat, err1 := strconv.ParseFloat(m[1], 64)
			lon, err2 := strconv.ParseFloat(m[2], 64)
			if err1 == nil && err2 == nil && validCoord(lat, lon) {
				return lat, lon, true
			}
		}
	}
	return 0, 0, false
}

// validCoord rejects out-of-range and 0,0 coordinates.
func validCoord(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 && !(lat == 0 && lon == 0)
}

// typeFor is the location.md type for a list: options.types[list], else the list name in lower case.
func typeFor(list string, types map[string]string) string {
	for k, v := range types {
		if strings.EqualFold(k, list) {
			return v
		}
	}
	return strings.ToLower(strings.TrimSpace(list))
}

// str is m[key] as a trimmed string ("" when missing).
func str(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

// num reads a number given as a JSON number or string.
func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	}
	return 0
}

// firstStr is the first non-empty value.
func firstStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
