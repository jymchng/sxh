package server

// Feature reduced_mode: session config reduced_mode ("bare", "safe") and
// setting_sources deciding which skills, commands, agents and hooks
// load (docs/protocol.md "Reduced modes").
func init() { RegisterFeatures("reduced_mode") }
