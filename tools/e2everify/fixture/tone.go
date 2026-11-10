package fixture

// WriteTone writes one clipSeconds mono 16-bit PCM sine tone to path. Scenarios
// use it to create an extra track inside the temporary data folder.
func WriteTone(path string, freq float64) error {
	return writeWAV(path, freq)
}
