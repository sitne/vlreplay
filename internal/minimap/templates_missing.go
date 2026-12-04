package minimap

// MissingTemplates lists the configured agents the detector could not build a
// template for, in sorted order. The detector still finds the markers of the
// agents it does have a template for; the list lets the caller report which
// agents an analysis can never name.
func (d *ClassicalDetector) MissingTemplates() []string {
	if d == nil {
		return nil
	}
	return append([]string(nil), d.missing...)
}

// filterAgentTemplates drops the configured agents whose template is absent, so
// every later template lookup is sparsely populated but never nil.
func filterAgentTemplates(agents []string, templates map[string]*template) []string {
	kept := agents[:0]
	for _, slug := range agents {
		if templates[slug] != nil {
			kept = append(kept, slug)
		}
	}
	return kept
}
