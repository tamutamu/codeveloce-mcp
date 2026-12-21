package tools

func isStructuralSymbol(kind any) bool {
	switch kind {
	case "module", "namespace", "package", "class", "method", "constructor",
		"enum", "interface", "function", "struct", "event", "operator":
		return true
	default:
		return false
	}
}
