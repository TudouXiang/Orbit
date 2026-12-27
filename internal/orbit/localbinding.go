package orbit

// These names are an allowlist, not a way to supply commands through Unit.
// Only the Windows implementation can operate a matching local installation.
const (
	localPaseo  = "orbit-local:paseo"
	localHarbor = "orbit-local:harbor"
	localPanel  = "orbit-local:metacubexd"
	localMagpie = "orbit-local:magpie"
)

func localBindingPort(unit string) int {
	switch unit {
	case localPaseo:
		return 6767
	case localHarbor:
		return 8420
	case localPanel:
		return 9098
	case localMagpie:
		return 3425
	}
	return 0
}

func localBindingUnit(unit string) bool { return localBindingPort(unit) != 0 }
