package maps

import (
	"encoding/xml"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"gitlab.com/niharokz/kronos/internal/job"
)

// maps_export: paths.locations → a KML file (one folder per type) to import into Google
// My Maps (mymaps.google.com → Import), Organic Maps or OsmAnd. Rewritten only when it changes.
//
// Options:
//
//	file   <paths.natlas>/location.kml   where to write (relative = in the vault)

func init() { job.Register("maps_export", mapsExport) }

// mapsExport writes the KML.
func mapsExport(c *job.Ctx) error {
	pf, err := readPlaces(c.Path("locations")) // kronos.yml: paths.locations
	if err != nil {
		return err
	}
	out := filepath.Join(c.Path("natlas"), "location.kml") // kronos.yml: paths.natlas
	if c.String("file", "") != "" {
		out = c.VaultFile("file", "") // kronos.yml: jobs.maps_export.options.file
	}
	kml, n := buildKML(pf.places)
	old, _ := readIfExists(out)
	if old == kml {
		c.Log.Skip("%s unchanged (%d places)", filepath.Base(out), n)
		return nil
	}
	if err := c.MkdirAll(filepath.Dir(out)); err != nil {
		return err
	}
	if err := c.WriteFile(out, []byte(kml)); err != nil {
		return err
	}
	c.Log.OK("Wrote %s: %d places", filepath.Base(out), n)
	return nil
}

// buildKML renders places with coordinates, grouped by type, sorted by name.
func buildKML(places []Place) (string, int) {
	byType := map[string][]Place{}
	for _, p := range places {
		if p.HasCoord && validCoord(p.Lat, p.Lon) {
			t := p.Type
			if t == "" {
				t = "places"
			}
			byType[t] = append(byType[t], p)
		}
	}
	types := make([]string, 0, len(byType))
	for t := range byType {
		types = append(types, t)
	}
	sort.Strings(types)
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<kml xmlns=\"http://www.opengis.net/kml/2.2\">\n<Document>\n<name>Locations</name>\n")
	n := 0
	for _, t := range types {
		list := byType[t]
		sort.SliceStable(list, func(i, k int) bool { return strings.ToLower(list[i].Name) < strings.ToLower(list[k].Name) })
		fmt.Fprintf(&b, "<Folder>\n<name>%s</name>\n", esc(t))
		for _, p := range list {
			var desc []string
			for _, s := range []string{p.Address, p.Note, p.URL} {
				if s != "" {
					desc = append(desc, s)
				}
			}
			fmt.Fprintf(&b, "<Placemark><name>%s</name>", esc(p.Name))
			if len(desc) > 0 {
				fmt.Fprintf(&b, "<description>%s</description>", esc(strings.Join(desc, "\n")))
			}
			fmt.Fprintf(&b, "<Point><coordinates>%s,%s,0</coordinates></Point></Placemark>\n", coord(p.Lon), coord(p.Lat))
			n++
		}
		b.WriteString("</Folder>\n")
	}
	b.WriteString("</Document>\n</kml>\n")
	return b.String(), n
}

// esc escapes text for XML.
func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
