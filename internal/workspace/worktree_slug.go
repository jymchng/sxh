package workspace

import (
	"crypto/rand"
	"encoding/binary"
	"strings"
)

// Words of a worktree's generated name.
var (
	slugAdjectives = strings.Fields(`
		abundant ancient bright calm cheerful clever cozy curious dapper dazzling deep delightful eager
		elegant enchanted fancy fluffy gentle gleaming golden graceful happy hidden humble jolly joyful
		keen kind lively lovely lucky luminous magical majestic mellow merry mighty misty noble peaceful
		playful polished precious proud quiet quirky radiant rosy serene shiny silly sleepy smooth snazzy
		snug snuggly soft sparkling spicy splendid sprightly starry steady sunny swift tender tidy toasty
		tranquil twinkly valiant vast velvet vivid warm whimsical wild wise witty wondrous zany zesty
		zippy breezy bubbly buzzing cheeky cosmic cozy crispy`)
	slugVerbs = strings.Fields(`
		baking beaming booping bouncing brewing bubbling chasing churning coalescing conjuring cooking
		crafting crunching cuddling dancing dazzling discovering doodling dreaming drifting enchanting
		exploring finding floating fluttering foraging forging frolicking gathering giggling gliding
		greeting growing hatching herding honking hopping hugging humming imagining inventing jingling
		juggling jumping kindling knitting launching leaping mapping marinating meandering mixing moseying
		munching napping nibbling noodling orbiting painting percolating petting plotting pondering
		popping`)
	slugNouns = strings.Fields(`
		aurora avalanche blossom breeze brook bubble canyon cascade cloud clover comet coral cosmos creek
		crescent crystal dawn dewdrop dusk eclipse ember feather fern firefly flame flurry fog forest
		frost galaxy garden glacier glade grove harbor horizon island lagoon lake leaf lightning meadow
		meteor mist moon moonbeam mountain nebula nova ocean orbit pebble petal pine planet pond puddle
		quasar rain rainbow reef ripple river shore sky snowflake spark spring star stardust starlight
		storm stream summit sun sunbeam sunrise sunset thunder tide twilight valley volcano waterfall wave
		willow wind alpaca axolotl badger bear beaver bee bird bumblebee bunny cat chipmunk crab crane`)
)

// WorktreeSlug names a worktree nobody named, as Claude Code does
// ("jolly-dancing-shore"; live 2.1.354, zwt).
func WorktreeSlug() string {
	pick := func(words []string) string {
		var b [4]byte
		_, _ = rand.Read(b[:])
		return words[binary.BigEndian.Uint32(b[:])%uint32(len(words))]
	}
	return pick(slugAdjectives) + "-" + pick(slugVerbs) + "-" + pick(slugNouns)
}
