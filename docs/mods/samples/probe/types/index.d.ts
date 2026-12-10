export type ProbeCount = number

declare module 'claude-code' {
  interface PluginState {
    probe: { count: ProbeCount }
  }
}
