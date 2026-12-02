package composer

import (
	"sort"
	"strings"
)

// ":shortcode:" completion (COMP-21): after ":" and two characters the
// menu lists matching shortcodes; Tab or Enter replaces the token with the
// emoji. Typing the closing ":" of an exact shortcode also converts it.
// The table holds the common GitHub/Slack shortcodes.

var emojiTable = map[string]string{
	"+1": "👍", "-1": "👎", "thumbsup": "👍", "thumbsdown": "👎", "ok_hand": "👌", "wave": "👋",
	"clap": "👏", "pray": "🙏", "raised_hands": "🙌", "muscle": "💪", "point_right": "👉",
	"point_left": "👈", "point_up": "☝️", "point_down": "👇", "v": "✌️", "eyes": "👀",
	"smile": "😄", "smiley": "😃", "grin": "😁", "grinning": "😀", "laughing": "😆", "joy": "😂",
	"rofl": "🤣", "sweat_smile": "😅", "wink": "😉", "blush": "😊", "slightly_smiling_face": "🙂",
	"upside_down_face": "🙃", "heart_eyes": "😍", "kissing_heart": "😘", "yum": "😋",
	"stuck_out_tongue": "😛", "sunglasses": "😎", "nerd_face": "🤓", "thinking": "🤔",
	"neutral_face": "😐", "expressionless": "😑", "no_mouth": "😶", "smirk": "😏",
	"unamused": "😒", "roll_eyes": "🙄", "grimacing": "😬", "relieved": "😌", "pensive": "😔",
	"sleepy": "😪", "sleeping": "😴", "mask": "😷", "nauseated_face": "🤢", "sneezing_face": "🤧",
	"hot_face": "🥵", "cold_face": "🥶", "dizzy_face": "😵", "exploding_head": "🤯",
	"cowboy_hat_face": "🤠", "partying_face": "🥳", "confused": "😕", "worried": "😟",
	"slightly_frowning_face": "🙁", "open_mouth": "😮", "astonished": "😲", "flushed": "😳",
	"pleading_face": "🥺", "cry": "😢", "sob": "😭", "scream": "😱", "confounded": "😖",
	"disappointed": "😞", "sweat": "😓", "weary": "😩", "tired_face": "😫", "yawning_face": "🥱",
	"triumph": "😤", "rage": "😡", "angry": "😠", "skull": "💀", "poop": "💩", "clown_face": "🤡",
	"ghost": "👻", "alien": "👽", "robot": "🤖", "smiley_cat": "😺", "see_no_evil": "🙈",
	"heart": "❤️", "orange_heart": "🧡", "yellow_heart": "💛", "green_heart": "💚",
	"blue_heart": "💙", "purple_heart": "💜", "black_heart": "🖤", "broken_heart": "💔",
	"sparkling_heart": "💖", "100": "💯", "boom": "💥", "collision": "💥", "dizzy": "💫",
	"sweat_drops": "💦", "zzz": "💤", "fire": "🔥", "sparkles": "✨", "star": "⭐", "star2": "🌟",
	"zap": "⚡", "snowflake": "❄️", "rainbow": "🌈", "sunny": "☀️", "cloud": "☁️", "umbrella": "☂️",
	"tada": "🎉", "confetti_ball": "🎊", "balloon": "🎈", "gift": "🎁", "trophy": "🏆",
	"medal_sports": "🏅", "rocket": "🚀", "airplane": "✈️", "car": "🚗", "bike": "🚲",
	"warning": "⚠️", "no_entry": "⛔", "x": "❌", "heavy_check_mark": "✔️", "white_check_mark": "✅",
	"ballot_box_with_check": "☑️", "question": "❓", "exclamation": "❗", "bangbang": "‼️",
	"bulb": "💡", "memo": "📝", "pencil2": "✏️", "book": "📖", "books": "📚", "bookmark": "🔖",
	"link": "🔗", "paperclip": "📎", "pushpin": "📌", "scissors": "✂️", "lock": "🔒",
	"unlock": "🔓", "key": "🔑", "hammer": "🔨", "wrench": "🔧", "gear": "⚙️", "nut_and_bolt": "🔩",
	"toolbox": "🧰", "mag": "🔍", "mag_right": "🔎", "chart_with_upwards_trend": "📈",
	"chart_with_downwards_trend": "📉", "bar_chart": "📊", "clipboard": "📋", "calendar": "📆",
	"package": "📦", "inbox_tray": "📥", "outbox_tray": "📤", "email": "📧", "bell": "🔔",
	"no_bell": "🔕", "computer": "💻", "keyboard": "⌨️", "desktop_computer": "🖥️",
	"floppy_disk": "💾", "cd": "💿", "battery": "🔋", "electric_plug": "🔌", "bug": "🐛",
	"ant": "🐜", "bee": "🐝", "beetle": "🐞", "snake": "🐍", "turtle": "🐢", "whale": "🐳",
	"dog": "🐶", "cat": "🐱", "mouse": "🐭", "fox_face": "🦊", "panda_face": "🐼", "unicorn": "🦄",
	"penguin": "🐧", "octopus": "🐙", "crab": "🦀", "seedling": "🌱", "evergreen_tree": "🌲",
	"cactus": "🌵", "four_leaf_clover": "🍀", "maple_leaf": "🍁", "rose": "🌹", "sunflower": "🌻",
	"apple": "🍎", "lemon": "🍋", "pizza": "🍕", "hamburger": "🍔", "coffee": "☕", "tea": "🍵",
	"beer": "🍺", "beers": "🍻", "cake": "🍰", "cookie": "🍪", "construction": "🚧",
	"rotating_light": "🚨", "stop_sign": "🛑", "checkered_flag": "🏁", "triangular_flag_on_post": "🚩",
	"hourglass": "⌛", "hourglass_flowing_sand": "⏳", "stopwatch": "⏱️", "alarm_clock": "⏰",
	"recycle": "♻️", "arrow_right": "➡️", "arrow_left": "⬅️", "arrow_up": "⬆️", "arrow_down": "⬇️",
	"repeat": "🔁", "heavy_plus_sign": "➕", "heavy_minus_sign": "➖", "infinity": "♾️",
	"globe_with_meridians": "🌐", "earth_americas": "🌎", "moon": "🌙", "new_moon": "🌑",
	"crystal_ball": "🔮", "dart": "🎯", "game_die": "🎲", "art": "🎨", "musical_note": "🎵",
	"shipit": "🐿️", "squirrel": "🐿️", "brain": "🧠", "lady_beetle": "🐞", "test_tube": "🧪",
	"microscope": "🔬", "telescope": "🔭", "lipstick": "💄", "ring": "💍", "gem": "💎",
	"moneybag": "💰", "dollar": "💵", "credit_card": "💳", "chart": "💹", "speech_balloon": "💬",
	"thought_balloon": "💭", "loudspeaker": "📢", "mega": "📣", "lock_with_ink_pen": "🔏",
	"shield": "🛡️", "label": "🏷️", "file_folder": "📁", "open_file_folder": "📂",
	"page_facing_up": "📄", "scroll": "📜", "card_index": "📇", "wastebasket": "🗑️",
}

var emojiNames = func() []string {
	out := make([]string, 0, len(emojiTable))
	for k := range emojiTable {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}()

// emojiRows lists shortcodes for a query: prefix matches first, then
// substring matches, alphabetical within each group.
func emojiRows(q string) []menuRow {
	var prefix, sub []string
	for _, n := range emojiNames {
		switch {
		case strings.HasPrefix(n, q):
			prefix = append(prefix, n)
		case strings.Contains(n, q):
			sub = append(sub, n)
		}
	}
	names := append(prefix, sub...)
	out := make([]menuRow, len(names))
	for i, n := range names {
		e := emojiTable[n]
		out[i] = menuRow{label: e + " :" + n + ":", insert: e}
	}
	return out
}

// Emoji returns the emoji of a shortcode (without colons).
func Emoji(shortcode string) (string, bool) {
	e, ok := emojiTable[strings.ToLower(shortcode)]
	return e, ok
}
