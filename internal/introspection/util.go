package introspection

// #include "introspection.h"
import "C"
import (
	"encoding/json"
	"log"
	"os"
	"strings"
	"sync"
	"unicode"
	"unsafe"
)

var cStringsCache sync.Map

// cachedCString returns a cached C string
func cachedCString(str string) *C.char {
	if cstr, ok := cStringsCache.Load(str); ok {
		return cstr.(*C.char)
	}
	cstr := C.CString(str)
	cStringsCache.Store(str, cstr)
	return cstr
}

// snakeToCamel converts a snake_case string to CamelCase
func snakeToCamel(s string) string {
	parts := strings.Split(s, "_")
	for i := range parts {
		parts[i] = strings.Title(parts[i])
	}
	return strings.Join(parts, "")
}

// formatGoIdentifier formats a name to a go identifier
func formatGoIdentifier(name string) string {
	s := snakeToCamel(formatIdentifier(name))

	// first letter lower case
	if len(s) == 0 {
		return s
	}

	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// formatIdentifier formats a name to an identifier
func formatIdentifier(name string) string {
	if name == "buffer" {
		return "buf"
	}
	// Handle Go keywords
	switch name {
	case "type", "func", "map", "range", "select", "case", "default":
		return name + "_"
	}
	// handle hyphens
	name = strings.Replace(name, "-", "_", -1)
	return name
}

// enumValueGoNames names the Go constants for one enum's C values.
func enumValueGoNames(typeName string, isForeign bool, cNames []string) []string {
	prefix := sharedValuePrefix(cNames)
	names := make([]string, len(cNames))
	for i, cName := range cNames {
		name := formatEnumValueName(typeName, cName, prefix)
		// For "Foreign" types, strip the "Foreign" prefix from the values
		if isForeign && strings.HasPrefix(name, "Foreign") {
			name = strings.TrimPrefix(name, "Foreign")
		}
		names[i] = name
	}
	return names
}

// sharedValuePrefix returns the words every C value name starts with, up to and
// including the last shared underscore: VIPS_CICP_MATRIX_ for VIPS_CICP_MATRIX_RGB
// and VIPS_CICP_MATRIX_BT709.
func sharedValuePrefix(cNames []string) string {
	if len(cNames) < 2 {
		return ""
	}
	prefix := cNames[0]
	for _, name := range cNames[1:] {
		for !strings.HasPrefix(name, prefix) {
			prefix = prefix[:len(prefix)-1]
		}
	}
	return prefix[:strings.LastIndex(prefix, "_")+1]
}

// releasedEnumSpelling keeps the spelling of enum values already released under
// a type whose name is an acronym: PcsLab, not PCSLab.
var releasedEnumSpelling = map[string]string{
	"PCS": "Pcs",
}

// formatEnumValueName converts a C enum value name to a Go name. prefix is the
// part of the C name every value of the enum shares.
func formatEnumValueName(typeName, valueName, prefix string) string {
	// Convert to CamelCase
	camelValue := snakeToCamel(strings.ToLower(valueName))

	// The value already spells "Vips" + typeName or "VipsForeign" + typeName:
	// keep the rest, under the type's own spelling unless a released name
	// fixed another one.
	lowerCamelValue := strings.ToLower(camelValue)
	lowerTypeName := strings.ToLower(typeName)
	for _, lead := range []string{"vips", "vipsforeign"} {
		if strings.HasPrefix(lowerCamelValue, lead+lowerTypeName) {
			spelling, ok := releasedEnumSpelling[typeName]
			if !ok {
				spelling = typeName
			}
			return spelling + camelValue[len(lead)+len(typeName):]
		}
	}

	// The values share a prefix other than the type name, such as
	// VIPS_CICP_MATRIX_ on CICPMatrixCoefficients: drop it for the type name.
	if len(prefix) > len("VIPS_") && strings.HasPrefix(valueName, prefix) {
		return typeName + snakeToCamel(strings.ToLower(strings.TrimPrefix(valueName, prefix)))
	}

	// BandFormatFormat fix
	if typeName == "BandFormat" {
		typeName = "Band"
	}

	// Otherwise, prepend the type name
	return typeName + getGoEnumName(camelValue)
}

// getGoEnumName converts a C enum type name to a Go type name
func getGoEnumName(cName string) string {
	// Strip "Vips" prefix if present
	if strings.HasPrefix(cName, "Vips") {
		cName = cName[4:]
	}

	// Also strip "Foreign" prefix if present in both the original name
	// and after removing "Vips" prefix
	if strings.HasPrefix(cName, "Foreign") {
		cName = cName[7:]
	}

	return cName
}

// formatGoFunctionName formats an operation name to a Go function name
func formatGoFunctionName(name string) string {
	// Convert operation names to match existing Go function style
	// e.g., "extract_area" -> "ExtractArea"
	parts := strings.Split(name, "_")

	// Convert each part to title case
	for i, part := range parts {
		if len(part) > 0 {
			parts[i] = strings.ToUpper(part[0:1]) + part[1:]
		}
	}
	return strings.Join(parts, "")
}

// addAsterisk adds a * to the end of a type name if not already there
func addAsterisk(typeName string) string {
	if !strings.HasSuffix(typeName, "*") {
		return typeName + "*"
	}
	return typeName
}

// addOutputPointer adds an additional * for output parameters
func addOutputPointer(cType string, isOutput bool) string {
	if isOutput {
		return addAsterisk(cType)
	}
	return cType
}

// Helper function to check type names
func cTypeCheck(gtype C.GType, name string) bool {
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))

	cTypeNamePtr := C.get_type_name(gtype)
	if cTypeNamePtr == nil {
		return false
	}

	cTypeName := C.GoString(cTypeNamePtr)
	return cTypeName == name
}

func debugJson(data any, filename string) {
	// Debug: Write the parsed GIR to a JSON file
	jsonData, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		log.Printf("Warning: failed to marshal Enum Types to JSON: %v", err)
	} else {
		err = os.WriteFile(filename, jsonData, 0644)
		if err != nil {
			log.Printf("Warning: failed to write %s: %v", filename, err)
		} else {
			log.Printf("Wrote introspection dump to %s", filename)
		}
	}
}
