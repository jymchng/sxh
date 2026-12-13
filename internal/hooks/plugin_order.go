package hooks

// OrderPlugins puts the hooks of plugins in the order the settings keys
// prependPlugins and appendPlugins give (Claude Code 2.1.337): the
// plugins listed in prepend first, in the listed order; then the
// plugins neither list names, as they were; then the plugins listed in
// appendList, in the listed order. An entry is a plugin's name or its
// "name@marketplace" id. Hooks of no plugin (settings files, skills,
// the session) keep their places, and so do a plugin's own hooks among
// themselves. The list is returned as it is when neither key names a
// plugin that has hooks.
func OrderPlugins(list []Hook, prepend, appendList []string) []Hook {
	if len(prepend) == 0 && len(appendList) == 0 {
		return list
	}
	rank := func(h Hook) (tier, pos int) {
		id := h.Plugin
		if h.PluginMarketplace != "" {
			id += "@" + h.PluginMarketplace
		}
		for i, e := range prepend {
			if e == h.Plugin || e == id {
				return 0, i
			}
		}
		for i, e := range appendList {
			if e == h.Plugin || e == id {
				return 2, i
			}
		}
		return 1, 0
	}
	var slots []int
	moved := false
	for i, h := range list {
		if h.Plugin == "" {
			continue
		}
		slots = append(slots, i)
		if t, _ := rank(h); t != 1 {
			moved = true
		}
	}
	if !moved {
		return list
	}
	plugins := make([]Hook, len(slots))
	for i, s := range slots {
		plugins[i] = list[s]
	}
	// A stable insertion sort: the lists are short.
	for i := 1; i < len(plugins); i++ {
		for j := i; j > 0; j-- {
			ta, pa := rank(plugins[j-1])
			tb, pb := rank(plugins[j])
			if ta < tb || (ta == tb && pa <= pb) {
				break
			}
			plugins[j-1], plugins[j] = plugins[j], plugins[j-1]
		}
	}
	out := append([]Hook(nil), list...)
	for i, s := range slots {
		out[s] = plugins[i]
	}
	return out
}
