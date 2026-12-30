package keyboardlayout

// Native key layers outside the CLDR 43 Windows data in data.go. These are
// selected by the target layout, independent of the client and host OS.
// Modifier bits: Shift 0x02, right Ctrl 0x10, AltGr 0x40.
var nativeLayers = map[string]profile{
	// Canadian group selector: KBDCAN VK_OEM_8 and XKB ca(multix) level 5.
	// https://kbdlayout.info/KBDCAN/shiftstates
	// https://gitlab.freedesktop.org/xkeyboard-config/xkeyboard-config/-/blob/master/symbols/ca
	// Exclude group + Shift + Q (U+2126 vs U+03A9).
	// Use Shift + group + É for dot above. Group + period is a literal middle
	// dot on some layouts. Keep the existing AltGr stroke for the euro sign.
	"fr-CA-multilingual": {
		direct: []keyRun{
			{16, 4, "æ”¢ðœ"},
			{16, 10, "ŋħ→ĳĸŀµŉøþ"},
			{16, 21, "¶ßŧ↓“ł"},
			{16, 28, "←"},
			{16, 30, "¹²³¼½¾"},
			{16, 54, "―"},
			{18, 4, "Æ’©ÐŒªŊĦıĲ"},
			{18, 15, "Ŀº♪ØÞ"},
			{18, 21, "®§Ŧ↑‘Ł"},
			{18, 28, "¥"},
			{18, 30, "¡"},
			{18, 32, "£"},
			{18, 34, "⅜⅝⅞™±"},
			{18, 45, "¿"},
			{18, 53, "\u00ad×÷"},
			{18, 100, "¦"},
		},
		accents: []accentKey{
			{Stroke{16, 46}, " cCgGkKlLnNrRsStT", "¸çÇģĢķĶļĻņŅŗŖşŞţŢ"},
			{Stroke{16, 51}, " aAcCeEiIlLnNoOrRsSuUyYzZ", "´áÁćĆéÉíÍĺĹńŃóÓŕŔśŚúÚýÝźŹ"},
			{Stroke{18, 46}, " aAeEiIuU", "˛ąĄęĘįĮųŲ"},
			{Stroke{18, 47}, " aAuU", "˚åÅůŮ"},
			{Stroke{18, 48}, " aAeEiIoOuU", "¯āĀēĒīĪōŌūŪ"},
			{Stroke{18, 49}, " aAgGuU", "˘ăĂğĞŭŬ"},
			{Stroke{18, 51}, " oOuU", "˝őŐűŰ"},
			{Stroke{18, 52}, " cCdDeElLnNrRsStTzZ", "ˇčČďĎěĚľĽňŇřŘšŠťŤžŽ"},
			{Stroke{18, 56}, " cCeEgGIzZ", "·ċĊėĖġĠİżŻ"},
		},
	},
}
