// Package assets embeds the checked-in animation sets so displayd can serve or
// upload them without a filesystem. Each set lives in animations/<set>/ with a
// manifest.json that maps conditions to GIF files; see internal/animset.
package assets

import "embed"

// Animations holds every animations/<set>/manifest.json and its GIFs. Previews
// and contact sheets are review material and are not embedded.
//
//go:embed animations/*/manifest.json animations/*/*.gif
var Animations embed.FS

// SeattleFerry is the directory of the weather-aware ferry set inside Animations.
const SeattleFerry = "animations/seattle-ferry"

// BusBoard and BusBoardRapidRide are the bus board background sets inside
// Animations: a green King County Metro coach and a red RapidRide coach.
const (
	BusBoard          = "animations/bus-board"
	BusBoardRapidRide = "animations/bus-board-rapidride"
)
