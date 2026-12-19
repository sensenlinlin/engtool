package main

import "github.com/egoist/mygo/ui"

// mustSVG wraps a 24x24 stroke icon body in the shared SVG envelope.
// Icons paint in currentColor, so their text colour styles them.
func mustSVG(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var (
	// brand + navigation
	iconBolt    = mustSVG(`<path fill="currentColor" stroke="none" d="M13.2 2 4.2 13.4a.6.6 0 0 0 .5 1h5.1l-.9 7.1a.6.6 0 0 0 1.1.4l9-11.4a.6.6 0 0 0-.5-1h-5.1l.9-7a.6.6 0 0 0-1.1-.5Z"/>`)
	iconScan    = mustSVG(`<path d="M3 7V5a2 2 0 0 1 2-2h2"/><path d="M17 3h2a2 2 0 0 1 2 2v2"/><path d="M21 17v2a2 2 0 0 1-2 2h-2"/><path d="M7 21H5a2 2 0 0 1-2-2v-2"/><path d="M7 12h10"/>`)
	iconSerial  = mustSVG(`<path d="M4 9h16a1 1 0 0 1 1 1v4a3 3 0 0 1-3 3H6a3 3 0 0 1-3-3v-4a1 1 0 0 1 1-1Z"/><circle cx="8.5" cy="13" r="1" fill="currentColor" stroke="none"/><circle cx="12" cy="13" r="1" fill="currentColor" stroke="none"/><circle cx="15.5" cy="13" r="1" fill="currentColor" stroke="none"/>`)
	iconPlug    = mustSVG(`<path d="M12 22v-5"/><path d="M9 8V2"/><path d="M15 8V2"/><path d="M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z"/>`)
	iconServer  = mustSVG(`<rect x="2" y="3" width="20" height="7" rx="2"/><rect x="2" y="14" width="20" height="7" rx="2"/><path d="M6 6.5h.01"/><path d="M6 17.5h.01"/>`)
	iconSend    = mustSVG(`<path d="M22 2 11 13"/><path d="M22 2 15 22l-4-9-9-4Z"/>`)
	iconMessage = mustSVG(`<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2Z"/>`)
	iconTable   = mustSVG(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 10h18"/><path d="M3 15h18"/><path d="M9 10v10"/>`)
	iconGlobe   = mustSVG(`<circle cx="12" cy="12" r="10"/><path d="M2 12h20"/><path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10Z"/>`)
	iconZap     = mustSVG(`<path d="M13 2 3 14h9l-1 8 10-12h-9l1-8Z"/>`)
	iconRadio   = mustSVG(`<circle cx="12" cy="12" r="2"/><path d="M16.24 7.76a6 6 0 0 1 0 8.49"/><path d="M7.76 16.24a6 6 0 0 1 0-8.49"/><path d="M19.07 4.93a10 10 0 0 1 0 14.14"/><path d="M4.93 19.07a10 10 0 0 1 0-14.14"/>`)
	iconCpu     = mustSVG(`<rect x="5" y="5" width="14" height="14" rx="2"/><rect x="9.5" y="9.5" width="5" height="5" rx="1"/><path d="M9 2v3"/><path d="M15 2v3"/><path d="M9 19v3"/><path d="M15 19v3"/><path d="M2 9h3"/><path d="M2 15h3"/><path d="M19 9h3"/><path d="M19 15h3"/>`)
	iconDrive   = mustSVG(`<path d="M22 12H2"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11Z"/><path d="M6 16h.01"/><path d="M10 16h.01"/>`)

	// sections + actions
	iconActivity = mustSVG(`<path d="M22 12h-4l-3 9L9 3l-3 9H2"/>`)
	iconTerminal = mustSVG(`<path d="m4 17 6-6-6-6"/><path d="M12 19h8"/>`)
	iconSliders  = mustSVG(`<path d="M4 21v-7"/><path d="M4 10V3"/><path d="M12 21v-9"/><path d="M12 8V3"/><path d="M20 21v-5"/><path d="M20 12V3"/><path d="M1 14h6"/><path d="M9 8h6"/><path d="M17 16h6"/>`)
	iconLayers   = mustSVG(`<path d="m12 2 9 5-9 5-9-5 9-5Z"/><path d="m3 12 9 5 9-5"/><path d="m3 17 9 5 9-5"/>`)
	iconPlay     = mustSVG(`<path d="M6 4.5v15a.6.6 0 0 0 .9.5l12.3-7.5a.6.6 0 0 0 0-1L6.9 4a.6.6 0 0 0-.9.5Z"/>`)
	iconStop     = mustSVG(`<rect x="5.5" y="5.5" width="13" height="13" rx="2.5"/>`)
	iconTrash    = mustSVG(`<path d="M3 6h18"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6"/><path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/><path d="M10 11v6"/><path d="M14 11v6"/>`)
	iconDownload = mustSVG(`<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/><path d="M12 15V3"/>`)
	iconSearch   = mustSVG(`<circle cx="11" cy="11" r="7"/><path d="m21 21-4.3-4.3"/>`)
	iconInfo     = mustSVG(`<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>`)
	iconWifi     = mustSVG(`<path d="M5 12.55a11 11 0 0 1 14.08 0"/><path d="M1.42 9a16 16 0 0 1 21.16 0"/><path d="M8.53 16.11a6 6 0 0 1 6.95 0"/><path d="M12 20h.01"/>`)
	iconPlus     = mustSVG(`<path d="M12 5v14"/><path d="M5 12h14"/>`)

	// files + transfer
	iconFolder     = mustSVG(`<path d="M4 20h16a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.93a2 2 0 0 1-1.66-.9l-.82-1.2A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13c0 1.1.9 2 2 2Z"/>`)
	iconFile       = mustSVG(`<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8Z"/><path d="M14 2v6h6"/>`)
	iconUpload     = mustSVG(`<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m17 8-5-5-5 5"/><path d="M12 3v12"/>`)
	iconRefresh    = mustSVG(`<path d="M3 12a9 9 0 0 1 15-6.7L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-15 6.7L3 16"/><path d="M3 21v-5h5"/>`)
	iconArrowUp    = mustSVG(`<path d="m5 12 7-7 7 7"/><path d="M12 19V5"/>`)
	iconArrowRight = mustSVG(`<path d="M5 12h14"/><path d="m13 6 6 6-6 6"/>`)
)
