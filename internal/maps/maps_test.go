package maps

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/store"
)

const kshanFile = `# Locations - Maps → Share adds here; edit freely. YAML.
locations:
- name: Home
  type: personal
  lat: 10.5
  lon: 20.25
  added: '2026-01-05'
- name: City Park
  type: places
  lat: 10.6123
  lon: 20.3456
  added: '2026-03-14'
`

const savedPlaces = `{"type":"FeatureCollection","features":[
 {"type":"Feature","geometry":{"type":"Point","coordinates":[20.3457,10.6124]},"properties":{"google_maps_url":"http://maps.google.com/?cid=1","location":{"name":"City Park","address":"Old Town"}}},
 {"type":"Feature","geometry":{"type":"Point","coordinates":[20.4101,10.7352]},"properties":{"google_maps_url":"http://maps.google.com/?cid=2","location":{"name":"yes","address":"A street, Town"},"Comment":"on: the corner"}},
 {"type":"Feature","geometry":{"type":"Point","coordinates":[0,0]},"properties":{"Title":"Old style","Location":{"Address":"X","Geo Coordinates":{"Latitude":"10.25","Longitude":"20.5"}}}}
]}`

const listCSV = "Title,Note,URL,Comment\n" +
	"Dosa Corner,try the ghee roast,\"https://www.google.com/maps/place/Dosa/@10.9111,20.6222,17z\",\n" +
	"No coords,,https://www.google.com/maps/search/?api=1&query=Some+Place,\n" +
	"Pin,,https://www.google.com/maps/place/x/data=!3d11.0001!4d21.0002,\n"

// testCtx: a vault with location.md, the maps inbox, a fixed clock.
func testCtx(t *testing.T, dry bool, opts map[string]any) (*job.Ctx, string, *bytes.Buffer) {
	t.Helper()
	vault := t.TempDir()
	cfg, err := config.Parse([]byte("paths: { vault: "+vault+", logs: '' }\n"), "t.yml")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(vault, "data", "kronos", "inbox", "maps"), 0o755)
	os.WriteFile(filepath.Join(vault, "data", "location.md"), []byte(kshanFile), 0o644)
	out := &bytes.Buffer{}
	c := job.NewCtx(context.Background(), cfg, config.Job{Name: "maps_import", Options: opts}, dry, out)
	c.Now = time.Date(2026, 12, 24, 4, 25, 0, 0, time.Local)
	c.Today = time.Date(2026, 12, 24, 0, 0, 0, 0, time.Local)
	return c, vault, out
}

func drop(t *testing.T, vault, name string, data []byte) {
	t.Helper()
	p := filepath.Join(vault, "data", "kronos", "inbox", "maps", name)
	os.WriteFile(p, data, 0o644)
	old := time.Date(2026, 12, 24, 4, 0, 0, 0, time.Local)
	os.Chtimes(p, old, old)
}

// A Takeout zip: new places are appended in Kshan's style, existing lines untouched, no ids,
// duplicates and places without coordinates skipped, the zip moved to done/.
func TestImportZip(t *testing.T) {
	c, vault, out := testCtx(t, false, map[string]any{"types": map[string]any{"Want to go": "food"}})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("Takeout/Maps (your places)/Saved Places.json")
	w.Write([]byte(savedPlaces))
	w, _ = zw.Create("Takeout/Saved/Want to go.csv")
	w.Write([]byte(listCSV))
	w, _ = zw.Create("Takeout/archive_browser.html")
	w.Write([]byte("x"))
	zw.Close()
	drop(t, vault, "takeout-001.zip", buf.Bytes())

	if err := mapsImport(c); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	raw, _ := os.ReadFile(filepath.Join(vault, "data", "location.md"))
	text := string(raw)
	if !strings.HasPrefix(text, kshanFile) {
		t.Fatalf("existing lines changed:\n%s", text)
	}
	added := strings.TrimPrefix(text, kshanFile)
	for _, want := range []string{"- name: 'yes'\n  type: saved places\n  lat: 10.7352\n  lon: 20.4101\n  address: A street, Town\n",
		"note: 'on: the corner'", "- name: Old style\n", "lat: 10.25", "- name: Dosa Corner\n  type: food\n  lat: 10.9111\n  lon: 20.6222\n",
		"- name: Pin\n", "added: '2026-12-24'"} {
		if !strings.Contains(added, want) {
			t.Errorf("missing %q in:\n%s", want, added)
		}
	}
	if strings.Contains(added, "City Park") || strings.Contains(added, "No coords") || strings.Contains(added, "id:") {
		t.Errorf("duplicate, no-coordinate place or id written:\n%s", added)
	}
	recs, err := store.LoadRecords(filepath.Join(vault, "data", "location.md"), "locations", true)
	if err != nil || len(recs) != 6 {
		t.Fatalf("records %d %v", len(recs), err)
	}
	if done, _ := filepath.Glob(filepath.Join(vault, "data", "kronos", "inbox", "maps", "done", "*takeout-001.zip")); len(done) != 1 {
		t.Error("zip not moved to done/")
	}
	if !strings.Contains(out.String(), "1 without coordinates skipped (No coords)") {
		t.Errorf("log:\n%s", out)
	}
	notes, _ := filepath.Glob(filepath.Join(vault, "data", "outbox", "*-notice.json"))
	if len(notes) != 1 {
		t.Errorf("notices: %d", len(notes))
	}
	// the same file again: nothing new, file unchanged
	drop(t, vault, "again.zip", buf.Bytes())
	if err := mapsImport(c); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(filepath.Join(vault, "data", "location.md")); string(again) != text {
		t.Error("second import changed the file")
	}
}

// An unreadable file goes to failed/ with an error; a file still arriving waits; dry run changes nothing.
func TestImportFailedSettleAndDryRun(t *testing.T) {
	c, vault, _ := testCtx(t, false, nil)
	drop(t, vault, "broken.json", []byte("{not json"))
	fresh := filepath.Join(vault, "data", "kronos", "inbox", "maps", "fresh.csv")
	os.WriteFile(fresh, []byte(listCSV), 0o644)
	os.Chtimes(fresh, c.Now, c.Now)
	err := mapsImport(c)
	if err == nil || !strings.Contains(err.Error(), "broken.json") {
		t.Errorf("want failure, got %v", err)
	}
	if f, _ := filepath.Glob(filepath.Join(vault, "data", "kronos", "inbox", "maps", "failed", "*broken.json")); len(f) != 1 {
		t.Error("broken file not in failed/")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("a file still arriving was moved")
	}

	d, vault2, out := testCtx(t, true, nil)
	drop(t, vault2, "Want to go.csv", []byte(listCSV))
	if err := mapsImport(d); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(vault2, "data", "location.md")); string(raw) != kshanFile || !strings.Contains(out.String(), "~ would move") {
		t.Errorf("dry run changed something:\n%s", out)
	}
}

// Indented lists, an empty "locations: []" and a missing file are all appended to correctly;
// a file where locations isn't last is refused.
func TestAppendStyles(t *testing.T) {
	dir := t.TempDir()
	p := Place{Name: "New", Type: "places", Lat: 1.5, Lon: 2.5, HasCoord: true}
	for name, tc := range map[string]struct{ in, wantRow string }{
		"indented": {"locations:\n  - name: A\n    lat: 1.0\n    lon: 1.0\n", "  - name: New\n    type: places\n"},
		"empty":    {"# header\nlocations: []\n", "\n- name: New\n"},
		"missing":  {"", "locations:\n- name: New\n"},
	} {
		path := filepath.Join(dir, name+".md")
		if tc.in != "" {
			os.WriteFile(path, []byte(tc.in), 0o644)
		}
		pf, err := readPlaces(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out, err := pf.withAppended([]Place{p}, "2026-12-24")
		if err != nil || !strings.Contains(string(out), tc.wantRow) {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
	bad := filepath.Join(dir, "bad.md")
	os.WriteFile(bad, []byte("locations:\n- name: A\nother: 1\n"), 0o644)
	if _, err := readPlaces(bad); err == nil || !strings.Contains(err.Error(), "last key") {
		t.Errorf("want last-key error, got %v", err)
	}
}

// Links with coordinates in their common shapes.
func TestCoordsFromURL(t *testing.T) {
	for in, want := range map[string][2]float64{
		"https://www.google.com/maps/place/X/@10.97,20.59,17z":         {10.97, 20.59},
		"https://www.google.com/maps/place/X/data=!4m2!3d10.5!4d20.25": {10.5, 20.25},
		"https://www.google.com/maps/search/?api=1&query=10.9%2C20.6":  {10.9, 20.6},
		"https://maps.google.com/?q=-33.86,151.21":                     {-33.86, 151.21},
	} {
		lat, lon, ok := coordsFromURL(in)
		if !ok || lat != want[0] || lon != want[1] {
			t.Errorf("%s → %v %v %v", in, lat, lon, ok)
		}
	}
	if _, _, ok := coordsFromURL("https://maps.app.goo.gl/abc"); ok {
		t.Error("short link has no coordinates")
	}
}

// maps_export writes one folder per type, escaped, and only rewrites on change.
func TestExportKML(t *testing.T) {
	c, vault, out := testCtx(t, false, nil)
	c.Job.Name = "maps_export"
	if err := mapsExport(c); err != nil {
		t.Fatal(err)
	}
	kml, _ := os.ReadFile(filepath.Join(vault, "data", "kronos", "location.kml"))
	for _, want := range []string{"<Folder>\n<name>personal</name>", "<name>Home</name>", "<coordinates>20.3456,10.6123,0</coordinates>"} {
		if !strings.Contains(string(kml), want) {
			t.Errorf("missing %q:\n%s", want, kml)
		}
	}
	if err := mapsExport(c); err != nil || !strings.Contains(out.String(), "unchanged") {
		t.Errorf("second run: %v\n%s", err, out)
	}
	if s, _ := buildKML([]Place{{Name: "A & <B>", Lat: 1, Lon: 2, HasCoord: true}}); !strings.Contains(s, "A &amp; &lt;B&gt;") {
		t.Errorf("not escaped: %s", s)
	}
}
