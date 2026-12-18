package vodanalyze

import (
	"os"
	"path/filepath"
	"strings"
)

const utilityONNXModelEnv = "VLREPLAY_UTILITY_ONNX"

// resolveSecondaryUtilityONNX finds an optional secondary ONNX model for
// utility detection (smokes, walls, scans, deployables) next to the primary
// player model, or from VLREPLAY_UTILITY_ONNX.
func resolveSecondaryUtilityONNX(primaryModelPath string) (modelPath, classesPath string, ok bool) {
	if env := strings.TrimSpace(os.Getenv(utilityONNXModelEnv)); env != "" {
		if st, err := os.Stat(env); err == nil && !st.IsDir() {
			cls := matchingClassesJSON(env)
			if cls != "" {
				return env, cls, true
			}
		}
		return "", "", false
	}
	if strings.TrimSpace(primaryModelPath) == "" {
		return "", "", false
	}
	dir := filepath.Dir(primaryModelPath)
	candidates := []struct{ model, classes string }{
		{"valorant-minimap-v2.onnx", "classes_v2.json"},
		{"valorant-minimap-v34.onnx", "classes_v34.json"},
	}
	for _, c := range candidates {
		mp := filepath.Join(dir, c.model)
		cp := filepath.Join(dir, c.classes)
		if filepath.Clean(mp) == filepath.Clean(primaryModelPath) {
			continue
		}
		if st, err := os.Stat(mp); err == nil && !st.IsDir() {
			if st2, err2 := os.Stat(cp); err2 == nil && !st2.IsDir() {
				return mp, cp, true
			}
		}
	}
	return "", "", false
}

func matchingClassesJSON(modelPath string) string {
	dir := filepath.Dir(modelPath)
	base := strings.TrimSuffix(filepath.Base(modelPath), filepath.Ext(modelPath))
	for _, name := range []string{
		strings.Replace(base, "valorant-minimap-", "classes_", 1) + ".json",
		base + ".classes.json",
		"classes.json",
	} {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}
