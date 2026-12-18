// Package decision2 reads live VALORANT HUD state with Gemini Decision 2.
//
// It ports RoundSeek's HUD question batch, response thresholds, and round
// building heuristics to standard-library Go. NewClient never reads the
// environment; pass an API key directly or obtain one with APIKeyFromEnv.
package decision2
