package plugin

// BuiltExample returns the directory of an example plugin built by TestMain.
func BuiltExample(name string) string { return built[name] }

// SetOfficial replaces the built-in official source for a test; call the
// returned function to put the previous one back.
func SetOfficial(url, keys string) (restore func()) {
	oldURL, oldKeys := officialIndexURL, officialKeys
	officialIndexURL, officialKeys = url, keys
	return func() { officialIndexURL, officialKeys = oldURL, oldKeys }
}
