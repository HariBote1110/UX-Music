package librarymetadata

import "strings"

// Adapter text is mapped explicitly so private diagnostics never become enum values.
var libraryOnlyReasons = map[string]string{
	"no readable local file":                                       "no readable local file",
	"file tags could not be read":                                  "file tags could not be read",
	"file tags are not writable":                                   "file tags are not writable",
	"audio format or file permissions do not permit tag writeback": "audio format or file permissions do not permit tag writeback",
	"unsupported format":                                           "unsupported format",
	"tag writeback was not requested":                              "tag writeback was not requested",
	"writetagsdisabled":                                            "writeTagsDisabled",
	"permission denied":                                            "audio format or file permissions do not permit tag writeback",
	"read-only file system":                                        "audio format or file permissions do not permit tag writeback",
	"unsupported audio format":                                     "unsupported format",
}

func normaliseLibraryOnlyReason(reason string) string {
	if value, ok := libraryOnlyReasons[strings.ToLower(strings.TrimSpace(reason))]; ok {
		return value
	}
	return "file tags are not writable"
}
