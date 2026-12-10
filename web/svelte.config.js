/**
 * Svelte compiler configuration.
 *
 * Without this file vite-plugin-svelte prints "no Svelte config found ... using
 * default configuration" on every build, which reads like a missing input
 * rather than a choice. Nothing is overridden here: no preprocessor is added and
 * no warning is filtered, so the a11y and reactivity diagnostics the compiler
 * emits keep reaching the console.
 */
export default {}
