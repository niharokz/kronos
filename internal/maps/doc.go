// Package maps holds Kronos's saved-places jobs (module "places").
//
//	takeout.go  Google Takeout readers: "Saved Places.json" (GeoJSON), list CSVs, a Takeout zip
//	places.go   location.md: read, de-duplicate, append new places without touching existing lines
//	import.go   maps_import — files dropped into paths.maps_inbox → new places in paths.locations
//	export.go   maps_export — paths.locations → location.kml for Google My Maps / Organic Maps
//
// Google has no API for saved places or lists; Takeout (takeout.google.com → Maps (your places)
// and Saved) is the only official export. Starred places come with coordinates; list CSVs often
// carry only a title and a link, so coordinates are read from the link when it has them and
// places without any are reported and skipped. location.md belongs to Kshan and Natlas: no ids
// are written, existing records are never rewritten, new ones are appended in the file's own style.
package maps
