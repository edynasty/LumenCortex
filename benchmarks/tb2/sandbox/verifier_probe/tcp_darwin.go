package main

// The Darwin control test is not evidence of a Linux TCP terminal state.
func tcpState(_ int) string { return "unknown" }
