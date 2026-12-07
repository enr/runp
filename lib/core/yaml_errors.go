package core

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// yamlUnknownFieldRe matches the error of yaml.v3 for a key that does not
// exist in the target struct.
var yamlUnknownFieldRe = regexp.MustCompile(`line (\d+): field (\S+) not found in type (?:\*)?core\.(\w+)`)

// yamlCoreTypeRe matches Go type names of this package in yaml.v3 errors.
var yamlCoreTypeRe = regexp.MustCompile(`(?:\*|\[\])*core\.(\w+)`)

// yamlSectionNames names the Runpfile sections decoded into each type.
var yamlSectionNames = map[string]string{
	"Runpfile":         "the Runpfile",
	"RunpUnit":         "unit",
	"HostProcess":      "host",
	"ContainerProcess": "container",
	"SSHTunnelProcess": "ssh_tunnel",
}

// yamlKeysByType lists the keys accepted by each struct type reachable from
// Runpfile, keyed by type name.
var yamlKeysByType = collectYAMLKeys(reflect.TypeOf(Runpfile{}))

func collectYAMLKeys(root reflect.Type) map[string][]string {
	out := map[string][]string{}
	var visit func(t reflect.Type)
	visit = func(t reflect.Type) {
		for t.Kind() == reflect.Ptr || t.Kind() == reflect.Slice || t.Kind() == reflect.Map || t.Kind() == reflect.Array {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || t.PkgPath() != root.PkgPath() {
			return
		}
		if _, seen := out[t.Name()]; seen {
			return
		}
		out[t.Name()] = nil
		keys := structYAMLKeys(t, visit)
		sort.Strings(keys)
		out[t.Name()] = keys
	}
	visit(root)
	return out
}

// structYAMLKeys returns the keys yaml.v3 accepts for struct t, calling visit
// on the type of every field.
func structYAMLKeys(t reflect.Type, visit func(reflect.Type)) []string {
	var keys []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("yaml")
		name, opts, _ := strings.Cut(tag, ",")
		if name == "-" {
			continue
		}
		if strings.Contains(opts, "inline") {
			keys = append(keys, structYAMLKeys(f.Type, visit)...)
			continue
		}
		if name == "" {
			name = strings.ToLower(f.Name)
		}
		keys = append(keys, name)
		visit(f.Type)
	}
	return keys
}

// FriendlyLoadError rewrites the errors of the YAML decoder in terms of the
// Runpfile: unknown keys are reported with the section they appear in and the
// closest valid key, and Go type names are replaced by section names.
func FriendlyLoadError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimPrefix(err.Error(), "yaml: unmarshal errors:\n")
	lines := strings.Split(msg, "\n")
	for i, line := range lines {
		lines[i] = friendlyYAMLLine(strings.TrimSpace(line))
	}
	return strings.Join(lines, "\n  ")
}

func friendlyYAMLLine(line string) string {
	if m := yamlUnknownFieldRe.FindStringSubmatch(line); m != nil {
		lineNo, key, typeName := m[1], m[2], m[3]
		s := fmt.Sprintf("line %s: unknown key %q in %s", lineNo, key, sectionName(typeName))
		if best := ClosestMatch(key, yamlKeysByType[typeName]); best != "" {
			s += fmt.Sprintf(" (did you mean %q?)", best)
		} else if keys := yamlKeysByType[typeName]; len(keys) > 0 {
			s += fmt.Sprintf(" (valid keys: %s)", strings.Join(keys, ", "))
		}
		return s
	}
	line = strings.TrimPrefix(line, "yaml: ")
	return yamlCoreTypeRe.ReplaceAllStringFunc(line, func(t string) string {
		m := yamlCoreTypeRe.FindStringSubmatch(t)
		return sectionName(m[1])
	})
}

func sectionName(typeName string) string {
	if n, ok := yamlSectionNames[typeName]; ok {
		return n
	}
	return strings.ToLower(typeName)
}
