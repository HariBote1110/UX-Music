package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// probeLayout asks the C compiler for every public struct and member; no ABI
// sizes, offsets or alignment values are encoded in the generator.
func probeLayout(header, notice string) ([]byte, error) {
	raw, e := os.ReadFile(header)
	if e != nil {
		return nil, e
	}
	structs := regexp.MustCompile(`(?s)typedef struct\s*\{([^}]+)\}\s*(uxm_\w+_t);`).FindAllSubmatch(raw, -1)
	if len(structs) == 0 {
		return nil, fmt.Errorf("no ABI structs in %s", header)
	}
	var c strings.Builder
	fmt.Fprintf(&c, "#include %q\n#include <stdio.h>\nint main(void) {\nprintf(\"{\");\n", header)
	for i, s := range structs {
		name := string(s[2])
		prefix := ""
		if i > 0 {
			prefix = ","
		}
		fmt.Fprintf(&c, "printf(%q, sizeof(%s), _Alignof(%s));\n", prefix+`"`+name+`":{"size":%zu,"alignment":%zu,"offsets":{`, name, name)
		fields := regexp.MustCompile(`(\w+)\s*;`).FindAllSubmatch(s[1], -1)
		for j, f := range fields {
			field := string(f[1])
			prefix = ""
			if j > 0 {
				prefix = ","
			}
			fmt.Fprintf(&c, "printf(%q, offsetof(%s,%s));\n", prefix+`"`+field+`":%zu`, name, field)
		}
		c.WriteString("printf(\"}}\");\n")
	}
	c.WriteString("printf(\"}\\n\"); return 0; }\n")
	source := c.String()
	tmp, e := os.MkdirTemp("", "uxm-abi-probe-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "layout.c")
	binary := filepath.Join(tmp, "layout")
	if e = os.WriteFile(path, []byte(source), 0644); e != nil {
		return nil, e
	}
	if e = command(tmp, "/usr/bin/cc", "-std=c11", "-Wall", "-Wextra", "-Werror", path, "-o", binary); e != nil {
		return nil, e
	}
	result, e := exec.Command(binary).Output()
	if e != nil {
		return nil, e
	}
	var layout map[string]any
	if e = json.Unmarshal(result, &layout); e != nil {
		return nil, fmt.Errorf("C probe JSON: %w: %s", e, result)
	}
	layout["_generated"] = map[string]string{"notice": notice}
	out, e := json.MarshalIndent(layout, "", "  ")
	return append(out, '\n'), e
}
