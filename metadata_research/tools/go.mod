module uxmusic/metadata_research/tools

go 1.25.5

require (
	github.com/dhowden/tag v0.0.0-20240417053706-3d75831295e8
	go.senan.xyz/taglib v0.15.0
)

require (
	github.com/tetratelabs/wazero v1.11.1-0.20260428013916-2bbd517b7633 // indirect
	golang.org/x/sys v0.43.0 // indirect
)

// Local cache
replace go.senan.xyz/taglib v0.15.0 => ../cache/modules/go.senan.xyz/taglib@v0.15.0

replace github.com/dhowden/tag v0.0.0-20240417053706-3d75831295e8 => ../cache/modules/github.com/dhowden/tag@v0.0.0-20240417053706-3d75831295e8

replace github.com/tetratelabs/wazero v1.11.1-0.20260428013916-2bbd517b7633 => ../cache/modules/github.com/tetratelabs/wazero@v1.11.1-0.20260428013916-2bbd517b7633

replace golang.org/x/sys v0.43.0 => ../cache/modules/golang.org/x/sys@v0.43.0
