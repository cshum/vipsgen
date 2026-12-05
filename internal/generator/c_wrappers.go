package generator

import (
	"fmt"
	"strings"

	"github.com/cshum/vipsgen/v2/internal/introspection"
)

// generateCFunctionSignature generates just the function signature for vips operations
func generateCFunctionSignature(op introspection.Operation, includeParamNames bool) string {
	var result strings.Builder
	result.WriteString(fmt.Sprintf("int vipsgen_%s(", op.Name))
	if len(op.Arguments) > 0 {
		for i, arg := range op.Arguments {
			if i > 0 {
				result.WriteString(", ")
			}
			if includeParamNames {
				result.WriteString(fmt.Sprintf("%s %s", arg.CType, arg.Name))
			} else {
				result.WriteString(arg.CType)
			}
		}
	}
	result.WriteString(")")
	return result.String()
}

func hasCArrayLengthParam(goType string) bool {
	return goType == "[]float64" || goType == "[]float32" ||
		goType == "[]int" || goType == "[]BlendMode" ||
		goType == "[]*C.VipsImage" || goType == "[]*Image"
}

func generateCWithOptionsSignature(op introspection.Operation) string {
	var result strings.Builder
	result.WriteString(fmt.Sprintf("int vipsgen_%s_with_options(", op.Name))

	if len(op.Arguments) > 0 {
		for i, arg := range op.Arguments {
			if i > 0 {
				result.WriteString(", ")
			}
			result.WriteString(fmt.Sprintf("%s %s", arg.CType, arg.Name))
		}
	}

	for i, opt := range op.OptionalInputs {
		if i > 0 || len(op.Arguments) > 0 {
			result.WriteString(", ")
		}
		result.WriteString(fmt.Sprintf("%s %s", opt.CType, opt.Name))

		if argPresence(opt) == PresencePointer {
			result.WriteString(fmt.Sprintf(", int %s_set", opt.Name))
		}

		if hasCArrayLengthParam(opt.GoType) {
			result.WriteString(fmt.Sprintf(", int %s_n", opt.Name))
		}
	}

	supportedOptionalOutputs := getSupportedOptionalOutputs(op)
	for i, opt := range supportedOptionalOutputs {
		if i > 0 || len(op.Arguments) > 0 || len(op.OptionalInputs) > 0 {
			result.WriteString(", ")
		}
		result.WriteString(fmt.Sprintf("%s %s", opt.CType, opt.Name))
	}

	result.WriteString(")")
	return result.String()
}

func writeCArrayDeclaration(result *strings.Builder, opName string, arg introspection.Argument, lengthExpr string) {
	arrayType := getArrayType(arg.GoType)
	switch arrayType {
	case "double":
		result.WriteString(fmt.Sprintf("    VipsArrayDouble *%s_array = NULL;\n", arg.Name))
		result.WriteString(fmt.Sprintf("    if (%s != NULL && %s > 0) { %s_array = vips_array_double_new(%s, %s); }\n", arg.Name, lengthExpr, arg.Name, arg.Name, lengthExpr))
	case "int":
		result.WriteString(fmt.Sprintf("    VipsArrayInt *%s_array = NULL;\n", arg.Name))
		if opName == "composite" && arg.Name == "mode" && lengthExpr == "n" {
			result.WriteString(fmt.Sprintf("    if (%s != NULL && %s > 1) { %s_array = vips_array_int_new(%s, %s-1); }\n", arg.Name, lengthExpr, arg.Name, arg.Name, lengthExpr))
		} else {
			result.WriteString(fmt.Sprintf("    if (%s != NULL && %s > 0) { %s_array = vips_array_int_new(%s, %s); }\n", arg.Name, lengthExpr, arg.Name, arg.Name, lengthExpr))
		}
	case "image":
		result.WriteString(fmt.Sprintf("    VipsArrayImage *%s_array = NULL;\n", arg.Name))
		result.WriteString(fmt.Sprintf("    if (%s != NULL && %s > 0) { %s_array = vips_array_image_new(%s, %s); }\n", arg.Name, lengthExpr, arg.Name, arg.Name, lengthExpr))
	}
}

func writeCArrayCleanups(result *strings.Builder, indent string, args []introspection.Argument) {
	for _, arg := range args {
		if strings.HasPrefix(arg.GoType, "[]") {
			arrayType := getArrayType(arg.GoType)
			if arrayType != "unknown" {
				result.WriteString(fmt.Sprintf("%sif (%s_array != NULL) { vips_area_unref(VIPS_AREA(%s_array)); }\n", indent, arg.Name, arg.Name))
			}
		}
	}
}

// matrixArgNames lists the coefficients vipsgen synthesised from a matrix
// argument, in order: affine's a, b, c, d. libvips has no such properties - the
// operation takes one `matrix` array - so the wrapper has to gather them back.
func matrixArgNames(op introspection.Operation) []string {
	var names []string
	for _, arg := range op.Arguments {
		if arg.SyntheticMatrix && !arg.IsOutput {
			names = append(names, arg.Name)
		}
	}
	return names
}

// presenceCSetter passes an option only when the caller supplied it. The set flag
// decides, so a zero value reaches libvips as the value it is.
func presenceCSetter(opt introspection.Argument) string {
	return fmt.Sprintf("(%s_set && vips_object_set(VIPS_OBJECT(operation), \"%s\", %s, NULL))",
		opt.Name, opt.Name, opt.Name)
}

// generateCFunctionDeclaration generates header declarations for vips operations
func generateCFunctionDeclaration(op introspection.Operation) string {
	var result strings.Builder
	if len(op.Arguments) == 0 {
		result.WriteString(fmt.Sprintf("int vipsgen_%s();", op.Name))
	} else {
		result.WriteString(generateCFunctionSignature(op, true))
		result.WriteString(";")
	}

	supportedOptionalOutputs := getSupportedOptionalOutputs(op)
	if len(op.OptionalInputs) > 0 || len(supportedOptionalOutputs) > 0 {
		result.WriteString("\n")
		result.WriteString(generateCWithOptionsSignature(op))
		result.WriteString(";")
	}
	return result.String()
}

// cWrapperPrelude holds C run before an operation's call. libvips 8.19.0 dropped
// draw_mask's vips_image_wio_input(mask) (libvips 0d9c65c3), so a lazy mask segfaults.
var cWrapperPrelude = map[string]string{
	"draw_mask": "    if (vips_image_wio_input(mask)) return -1;\n",
}

// isBufferLoad reports an operation that decodes a caller's buffer. libvips reads that
// buffer for as long as any image derived from the result lives, so the wrappers hand it
// a copy that libvips owns rather than the caller's Go memory.
func isBufferLoad(op introspection.Operation) bool {
	return strings.Contains(op.Name, "load_buffer") || op.Name == "thumbnail_buffer"
}

// generateCFunctionImplementation generates C implementations for vips operations
func generateCFunctionImplementation(op introspection.Operation) string {
	var result strings.Builder

	if len(op.Arguments) == 0 {
		result.WriteString(fmt.Sprintf("int vipsgen_%s() {\n", op.Name))
		result.WriteString(fmt.Sprintf("    return vips_%s(NULL);\n}", op.Name))
	} else {
		result.WriteString(generateCFunctionSignature(op, true))
		result.WriteString(" {\n")
		result.WriteString(cWrapperPrelude[op.Name])

		bufferLoad := isBufferLoad(op)
		if bufferLoad {
			result.WriteString("    void *copy = vipsgen_copy_buffer(buf, len);\n")
			result.WriteString("    if (!copy) return 1;\n")
			result.WriteString(fmt.Sprintf("    return vipsgen_own_buffer(vips_%s(", op.Name))
		} else {
			result.WriteString(fmt.Sprintf("    return vips_%s(", op.Name))
		}
		for i, arg := range op.Arguments {
			if i > 0 {
				result.WriteString(", ")
			}
			if bufferLoad && arg.Name == "buf" {
				result.WriteString("copy")
			} else if arg.IsSource {
				result.WriteString("(VipsSource*) " + arg.Name)
			} else if arg.IsTarget {
				result.WriteString("(VipsTarget*) " + arg.Name)
			} else {
				result.WriteString(arg.Name)
			}
		}
		if bufferLoad {
			result.WriteString(", NULL), out, copy);\n}")
		} else {
			result.WriteString(", NULL);\n}")
		}
	}

	supportedOptionalOutputs := getSupportedOptionalOutputs(op)
	if len(op.OptionalInputs) > 0 || len(supportedOptionalOutputs) > 0 {
		result.WriteString("\n\n")
		result.WriteString(generateCWithOptionsSignature(op))
		result.WriteString(" {\n")
		result.WriteString(fmt.Sprintf("    VipsOperation *operation = vips_operation_new(\"%s\");\n", op.Name))
		result.WriteString("    if (!operation) return 1;\n")

		isBufferLoadOperation := isBufferLoad(op)
		isBufferSaveOperation := strings.Contains(op.Name, "save_buffer")

		if isBufferLoadOperation {
			result.WriteString("    VipsBlob *blob = vips_blob_copy(buf, len);\n")
			result.WriteString("    if (!blob) { g_object_unref(operation); return 1; }\n")
		}

		for _, arg := range op.RequiredInputs {
			if strings.HasPrefix(arg.GoType, "[]") {
				writeCArrayDeclaration(&result, op.Name, arg, "n")
			}
		}
		for _, opt := range op.OptionalInputs {
			if strings.HasPrefix(opt.GoType, "[]") {
				writeCArrayDeclaration(&result, op.Name, opt, fmt.Sprintf("%s_n", opt.Name))
			}
		}
		matrixArgs := matrixArgNames(op)
		if len(matrixArgs) > 0 {
			result.WriteString(fmt.Sprintf("    double matrix_values[%d] = {%s};\n", len(matrixArgs), strings.Join(matrixArgs, ", ")))
			result.WriteString(fmt.Sprintf("    VipsArrayDouble *matrix_array = vips_array_double_new(matrix_values, %d);\n", len(matrixArgs)))
		}

		var allParamsList []string

		for _, arg := range op.Arguments {
			if arg.IsOutput {
				continue
			}
			if arg.IsInputN || arg.SyntheticMatrix {
				continue
			}

			if arg.IsArray {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vips_object_set(VIPS_OBJECT(operation), \"%s\", %s_array, NULL)", arg.Name, arg.Name))
			} else if arg.IsSource {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vips_object_set(VIPS_OBJECT(operation), \"%s\", (VipsSource*)%s, NULL)", arg.Name, arg.Name))
			} else if arg.IsTarget {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vips_object_set(VIPS_OBJECT(operation), \"%s\", (VipsTarget*)%s, NULL)", arg.Name, arg.Name))
			} else if (arg.Name == "buf" || arg.Name == "buffer") && isBufferLoadOperation {
				allParamsList = append(allParamsList,
					"vips_object_set(VIPS_OBJECT(operation), \"buffer\", blob, NULL)")
			} else if arg.Name == "len" && isBufferLoadOperation {
				continue
			} else if arg.GoType == "string" {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vips_object_set(VIPS_OBJECT(operation), \"%s\", %s, NULL)", arg.Name, arg.Name))
			} else if arg.GoType == "*C.VipsImage" {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vips_object_set(VIPS_OBJECT(operation), \"%s\", %s, NULL)", arg.Name, arg.Name))
			} else {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vips_object_set(VIPS_OBJECT(operation), \"%s\", %s, NULL)", arg.Name, arg.Name))
			}
		}

		if len(matrixArgs) > 0 {
			allParamsList = append(allParamsList,
				"vips_object_set(VIPS_OBJECT(operation), \"matrix\", matrix_array, NULL)")
		}

		for _, opt := range op.OptionalInputs {
			if argPresence(opt) == PresencePointer {
				allParamsList = append(allParamsList, presenceCSetter(opt))
				continue
			}
			if strings.HasPrefix(opt.GoType, "[]") {
				arrayType := getArrayType(opt.GoType)
				if arrayType == "double" {
					allParamsList = append(allParamsList,
						fmt.Sprintf("vipsgen_set_array_double(operation, \"%s\", %s_array)", opt.Name, opt.Name))
				} else if arrayType == "int" {
					allParamsList = append(allParamsList,
						fmt.Sprintf("vipsgen_set_array_int(operation, \"%s\", %s_array)", opt.Name, opt.Name))
				} else if arrayType == "image" {
					allParamsList = append(allParamsList,
						fmt.Sprintf("vipsgen_set_array_image(operation, \"%s\", %s_array)", opt.Name, opt.Name))
				}
			} else if opt.GoType == "bool" {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_bool(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if opt.GoType == "string" {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_string(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if opt.IsEnum {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_int(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if opt.GoType == "*C.VipsImage" {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_image(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if opt.GoType == "*Interpolate" || opt.GoType == "*C.VipsInterpolate" {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_interpolate(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if opt.IsSource {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_source(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if opt.IsTarget {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_target(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if opt.GoType == "int" {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_int(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if opt.GoType == "float64" {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_double(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if strings.Contains(opt.CType, "guint64") {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_guint64(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if strings.Contains(opt.CType, "unsigned int") || strings.Contains(opt.CType, "guint") {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_int(operation, \"%s\", %s)", opt.Name, opt.Name))
			} else if strings.Contains(opt.CType, "*") || strings.Contains(opt.GoType, "*") {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vips_object_set(VIPS_OBJECT(operation), \"%s\", %s, NULL)", opt.Name, opt.Name))
			} else {
				allParamsList = append(allParamsList,
					fmt.Sprintf("vipsgen_set_int(operation, \"%s\", %s)", opt.Name, opt.Name))
			}
		}

		if len(allParamsList) > 0 {
			result.WriteString("    if (\n        ")
			result.WriteString(strings.Join(allParamsList, " ||\n        "))
			result.WriteString("\n    ) {\n")

			if isBufferLoadOperation {
				result.WriteString("        vips_area_unref((VipsArea *)blob);\n")
			}

			if len(matrixArgs) > 0 {
				result.WriteString("        if (matrix_array != NULL) { vips_area_unref(VIPS_AREA(matrix_array)); }\n")
			}
			result.WriteString("        g_object_unref(operation);\n")
			writeCArrayCleanups(&result, "        ", op.RequiredInputs)
			writeCArrayCleanups(&result, "        ", op.OptionalInputs)

			result.WriteString("        return 1;\n    }\n")
		}

		if isBufferLoadOperation {
			result.WriteString("    vips_area_unref((VipsArea *)blob);\n")
		}
		if len(matrixArgs) > 0 {
			result.WriteString("    if (matrix_array != NULL) { vips_area_unref(VIPS_AREA(matrix_array)); }\n")
		}

		if isBufferSaveOperation {
			result.WriteString("    int result = vipsgen_operation_save_buffer(operation, buf, len);\n")
		} else {
			var outputParams []string
			var vectorOutputs []introspection.Argument
			for _, arg := range op.Arguments {
				// An IsOutputN length is part of the C signature, not a property of the operation.
				if arg.IsOutput && !arg.IsOutputN {
					if isVectorOutputArg(arg) {
						vectorOutputs = append(vectorOutputs, arg)
						outputParams = append(outputParams, fmt.Sprintf("\"%s\", &%s_owned", arg.Name, arg.Name))
					} else if arg.Name == "out" {
						outputParams = append(outputParams, "\"out\", out")
					} else if arg.CType == "double*" {
						outputParams = append(outputParams, fmt.Sprintf("\"%s\", %s", arg.Name, arg.Name))
					} else if arg.CType == "int*" {
						outputParams = append(outputParams, fmt.Sprintf("\"%s\", %s", arg.Name, arg.Name))
					} else {
						outputParams = append(outputParams, fmt.Sprintf("\"%s\", %s", arg.Name, arg.Name))
					}
				}
			}

			for _, opt := range supportedOptionalOutputs {
				outputParams = append(outputParams, fmt.Sprintf("\"%s\", %s", opt.Name, opt.Name))
			}

			// A vector output arrives as an owned VipsArrayDouble; copy it so one free path serves both callers.
			for _, arg := range vectorOutputs {
				result.WriteString(fmt.Sprintf("    VipsArrayDouble *%s_owned = NULL;\n", arg.Name))
			}

			outputParams = append(outputParams, "NULL")
			result.WriteString(fmt.Sprintf("    int result = vipsgen_operation_execute(operation, %s);\n", strings.Join(outputParams, ", ")))

			for _, arg := range vectorOutputs {
				lengthVar := fmt.Sprintf("%s_length", arg.Name)
				copyVar := fmt.Sprintf("%s_copy", arg.Name)
				result.WriteString(fmt.Sprintf("    if (result == 0 && %s_owned != NULL) {\n", arg.Name))
				result.WriteString(fmt.Sprintf("        int %s = (int) VIPS_AREA(%s_owned)->n;\n", lengthVar, arg.Name))
				result.WriteString(fmt.Sprintf("        double *%s = (double *) g_malloc(sizeof(double) * (%s > 0 ? %s : 1));\n", copyVar, lengthVar, lengthVar))
				result.WriteString(fmt.Sprintf("        if (%s > 0) memcpy(%s, VIPS_AREA(%s_owned)->data, sizeof(double) * %s);\n", lengthVar, copyVar, arg.Name, lengthVar))
				result.WriteString(fmt.Sprintf("        vips_area_unref(VIPS_AREA(%s_owned));\n", arg.Name))
				result.WriteString(fmt.Sprintf("        *%s = %s;\n", arg.Name, copyVar))
				for _, outArg := range op.Arguments {
					if outArg.IsOutputN {
						result.WriteString(fmt.Sprintf("        if (%s != NULL) *%s = %s;\n", outArg.Name, outArg.Name, lengthVar))
						break
					}
				}
				result.WriteString("    }\n")
			}
		}

		writeCArrayCleanups(&result, "    ", op.RequiredInputs)
		writeCArrayCleanups(&result, "    ", op.OptionalInputs)

		result.WriteString("    return result;\n}")
	}

	return result.String()
}
