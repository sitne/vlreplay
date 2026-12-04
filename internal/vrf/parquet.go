package vrf

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/parquet-go/parquet-go"
)

// ManifestLevel models one entry of vrfkit's level_names_and_times array.
type ManifestLevel struct {
	Name string `json:"name"`
	Time int64  `json:"time_ms"`
}

// ManifestField is one entry of a manifest net_field_export_groups[].fields
// declaration. Handle is the wire handle; Name the declared field identity.
type ManifestField struct {
	Handle             int64  `json:"handle"`
	Name               string `json:"name"`
	CompatibleChecksum int64  `json:"compatible_checksum"`
}

// ManifestGroup is one net_field_export_groups[] entry: the declared field
// layout of a class or RPC group.
type ManifestGroup struct {
	Path   string          `json:"path"`
	Fields []ManifestField `json:"fields"`
}

// Manifest models the subset of vrfkit's manifest.json consumed by the 2D
// replay bundle builder. The field names mirror crates/vrfkit/src/manifest.rs:
// there is no match_id/map_url/timestamp_utc — the replay GUID is `guid`
// (four int32 words), the map URL is level_names_and_times[0].name and the
// build string is replay_build.
type Manifest struct {
	GUID                 []int64          `json:"guid"`
	ReplayBuild          string           `json:"replay_build"`
	ReplayVersion        string           `json:"replay_version"`
	LevelNamesAndTimes   []ManifestLevel  `json:"level_names_and_times"`
	DurationMs           int64            `json:"duration_ms"`
	ElapsedMs            int64            `json:"elapsed_ms"`
	Players              []ManifestPlayer `json:"players"`
	NetFieldExportGroups []ManifestGroup  `json:"net_field_export_groups"`
	SourceSizeBytes      int64            `json:"source_size_bytes"`

	// Deprecated fields kept for fixture/back-compat: real vrfkit 0.7.0
	// manifests do not contain them, and bundle output prefers the real keys.
	MatchID      string `json:"match_id"`
	Branch       string `json:"branch"`
	MapURL       string `json:"map_url"`
	Map          string `json:"map"`
	TimestampUTC string `json:"timestamp_utc"`
}

// ResolveMapURL returns the canonical UE map asset path from manifest.json.
func (m *Manifest) ResolveMapURL() string {
	for _, lv := range m.LevelNamesAndTimes {
		if lv.Name != "" {
			return lv.Name
		}
	}
	if m.MapURL != "" {
		return m.MapURL
	}
	return m.Map
}

// ResolveMatchID formats the replay GUID the same way vlrr does
// (str() of a Python list: "[1, 2, 3, 4]"), falling back to the legacy
// fixture key.
func (m *Manifest) ResolveMatchID() string {
	if len(m.GUID) > 0 {
		parts := make([]string, len(m.GUID))
		for i, v := range m.GUID {
			parts[i] = fmt.Sprintf("%d", v)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return m.MatchID
}

// ResolveBranch returns the replay build string (vlrr's bundle.branch).
func (m *Manifest) ResolveBranch() string {
	if m.ReplayBuild != "" {
		return m.ReplayBuild
	}
	return m.Branch
}

// ResolveDurationMs returns the replay duration in milliseconds.
func (m *Manifest) ResolveDurationMs() int64 {
	if m.DurationMs > 0 {
		return m.DurationMs
	}
	return m.ElapsedMs
}

// ManifestPlayer is one player entry in vrfkit's manifest.json.
type ManifestPlayer struct {
	Subject           string  `json:"subject"`
	ActorNetGUID      *int64  `json:"actor_net_guid"`
	CharacterNetGUID  *int64  `json:"character_net_guid"`
	CharacterNetGUIDs []int64 `json:"character_net_guids"`
	Team              string  `json:"team"`
	Agent             string  `json:"agent"`
}

// ActorRow mirrors vrfkit's actors.parquet schema (crates/vrf-export/src/schema.rs).
type ActorRow struct {
	TimeMs       int64    `parquet:"time_ms"`
	PacketID     *int64   `parquet:"packet_id,optional"`
	ChannelIndex *int64   `parquet:"channel_index,optional"`
	ActorNetGUID int64    `parquet:"actor_net_guid"`
	Event        string   `parquet:"event,optional"`
	ClassPath    string   `parquet:"class_path,optional"`
	SpawnX       *float32 `parquet:"spawn_x,optional"`
	SpawnY       *float32 `parquet:"spawn_y,optional"`
	SpawnZ       *float32 `parquet:"spawn_z,optional"`
	SpawnYaw     *float32 `parquet:"spawn_yaw,optional"`
}

// NetGUIDRow mirrors vrfkit's net_guids.parquet schema.
type NetGUIDRow struct {
	NetGUID      int64   `parquet:"net_guid"`
	Path         *string `parquet:"path,optional"`
	OuterNetGUID *int64  `parquet:"outer_net_guid,optional"`
}

// MovementRow mirrors vrfkit's movement.parquet schema
// (crates/vrf-export/src/schema.rs). Only the columns the bundle needs are
// declared; the schema contract test pins them.
type MovementRow struct {
	TimeMs           int64   `parquet:"time_ms"`
	CharacterNetGUID int64   `parquet:"character_net_guid"`
	PosX             float32 `parquet:"pos_x"`
	PosY             float32 `parquet:"pos_y"`
	PosZ             float32 `parquet:"pos_z"`
	Yaw              float32 `parquet:"yaw"`
}

// EventRow mirrors vrfkit's events.parquet schema.
type EventRow struct {
	Group    string  `parquet:"group"`
	Metadata *string `parquet:"metadata,optional"`
	Time1    int64   `parquet:"time1"`
	Word0    *int64  `parquet:"word0,optional"`
	Word1    *int64  `parquet:"word1,optional"`
}

// FieldRow mirrors vrfkit's fields.parquet and checkpoint_fields.parquet
// schemas.
type FieldRow struct {
	TimeMs        int64    `parquet:"time_ms"`
	PacketID      *int64   `parquet:"packet_id,optional"`
	ChannelIndex  *int64   `parquet:"channel_index,optional"`
	ActorNetGUID  int64    `parquet:"actor_net_guid"`
	ObjectNetGUID *int64   `parquet:"object_net_guid,optional"`
	GroupPath     *string  `parquet:"group_path,optional"`
	Handle        *int64   `parquet:"handle,optional"`
	FieldName     string   `parquet:"field_name,optional"`
	BitCount      *int64   `parquet:"bit_count,optional"`
	RawBits       []byte   `parquet:"raw_bits,optional"`
	ValueI64      *int64   `parquet:"value_i64,optional"`
	ValueF64      *float64 `parquet:"value_f64,optional"`
	ValueBool     *bool    `parquet:"value_bool,optional"`
	ValueStr      *string  `parquet:"value_str,optional"`
}

// CheckpointExportGroupRow mirrors checkpoint_export_groups.parquet, used only
// to resolve the GroundVolumeComponent ClassNetCache declared slot count.
type CheckpointExportGroupRow struct {
	CheckpointIndex int64  `parquet:"checkpoint_index"`
	PathNameIndex   int64  `parquet:"path_name_index"`
	GroupPath       string `parquet:"group_path,optional"`
	DeclaredSlots   int64  `parquet:"declared_slots"`
}

// CheckpointExportFieldRow mirrors checkpoint_export_fields.parquet.
type CheckpointExportFieldRow struct {
	CheckpointIndex    int64  `parquet:"checkpoint_index"`
	PathNameIndex      int64  `parquet:"path_name_index"`
	Handle             int64  `parquet:"handle"`
	CompatibleChecksum int64  `parquet:"compatible_checksum"`
	RenderedName       string `parquet:"rendered_name,optional"`
}

// columnKind is the storage family a required column must belong to.
type columnKind int

const (
	colInt columnKind = iota
	colFloat
	colString
	colBool
	colBytes
)

func (k columnKind) String() string {
	switch k {
	case colInt:
		return "integer"
	case colFloat:
		return "float"
	case colString:
		return "string"
	case colBool:
		return "boolean"
	case colBytes:
		return "byte_array"
	}
	return "unknown"
}

// requiredColumn is one column the bundle builder reads. A vrfkit export that
// does not declare it is a schema break we refuse instead of silently
// zero-filling.
type requiredColumn struct {
	name string
	kind columnKind
}

// tableContract lists the columns each export table must provide for the
// bundle builder to be correct. It is a required subset of the real schema, so
// a column vrfkit stops exporting fails loudly instead of reading as zero.
var tableContract = map[string][]requiredColumn{
	"actors.parquet": {
		{"time_ms", colInt}, {"packet_id", colInt}, {"channel_index", colInt},
		{"actor_net_guid", colInt}, {"event", colString}, {"class_path", colString},
		{"spawn_x", colFloat}, {"spawn_y", colFloat}, {"spawn_z", colFloat},
		{"spawn_yaw", colFloat},
	},
	"events.parquet": {
		{"group", colString}, {"time1", colInt}, {"word0", colInt}, {"word1", colInt},
	},
	"fields.parquet": {
		{"time_ms", colInt}, {"packet_id", colInt}, {"channel_index", colInt},
		{"actor_net_guid", colInt}, {"object_net_guid", colInt}, {"group_path", colString},
		{"handle", colInt}, {"field_name", colString}, {"bit_count", colInt},
		{"raw_bits", colBytes}, {"value_i64", colInt}, {"value_f64", colFloat},
		{"value_bool", colBool}, {"value_str", colString},
	},
	"net_guids.parquet": {
		{"net_guid", colInt}, {"path", colString}, {"outer_net_guid", colInt},
	},
	"movement.parquet": {
		{"time_ms", colInt}, {"character_net_guid", colInt}, {"pos_x", colFloat},
		{"pos_y", colFloat}, {"pos_z", colFloat}, {"yaw", colFloat},
	},
	"checkpoint_fields.parquet": {
		{"time_ms", colInt}, {"packet_id", colInt}, {"channel_index", colInt},
		{"actor_net_guid", colInt}, {"object_net_guid", colInt}, {"group_path", colString},
		{"handle", colInt}, {"field_name", colString}, {"bit_count", colInt},
		{"raw_bits", colBytes}, {"value_i64", colInt}, {"value_f64", colFloat},
		{"value_bool", colBool}, {"value_str", colString},
	},
	"checkpoint_export_groups.parquet": {
		{"checkpoint_index", colInt}, {"path_name_index", colInt},
		{"group_path", colString}, {"declared_slots", colInt},
	},
	"checkpoint_export_fields.parquet": {
		{"checkpoint_index", colInt}, {"path_name_index", colInt},
		{"handle", colInt}, {"compatible_checksum", colInt}, {"rendered_name", colString},
	},
}

// ErrSchemaMismatch is wrapped by every Parquet schema contract failure.
var ErrSchemaMismatch = errors.New("vrfkit parquet schema mismatch")

// physicalKind maps a parquet physical type to the builder's storage family.
// BYTE_ARRAY covers both UTF8 strings and raw blobs; readers accept either.
func physicalKind(t parquet.Type) columnKind {
	switch t.Kind() {
	case parquet.Boolean:
		return colBool
	case parquet.Int32, parquet.Int64:
		return colInt
	case parquet.Float, parquet.Double:
		return colFloat
	default:
		return colBytes
	}
}

func kindCompatible(want, got columnKind) bool {
	if want == got {
		return true
	}
	if (want == colString && got == colBytes) || (want == colBytes && got == colString) {
		return true
	}
	return false
}

// validateParquetSchema checks that every required column exists with a
// compatible physical type, and returns the declared column names.
func validateParquetSchema(path string, pf *parquet.File) ([]string, error) {
	table := filepath.Base(path)
	want, ok := tableContract[table]
	if !ok {
		return nil, nil
	}
	declared := make(map[string]columnKind, 32)
	names := make([]string, 0, 32)
	for _, f := range pf.Schema().Fields() {
		declared[f.Name()] = physicalKind(f.Type())
		names = append(names, f.Name())
	}
	var missing []string
	var wrongType []string
	for _, col := range want {
		got, exists := declared[col.name]
		if !exists {
			missing = append(missing, col.name)
			continue
		}
		if !kindCompatible(col.kind, got) {
			wrongType = append(wrongType, fmt.Sprintf("%s (%s, want %s)", col.name, got, col.kind))
		}
	}
	if len(missing) > 0 || len(wrongType) > 0 {
		detail := make([]string, 0, 2)
		if len(missing) > 0 {
			detail = append(detail, "missing columns: "+strings.Join(missing, ", "))
		}
		if len(wrongType) > 0 {
			detail = append(detail, "wrong column type: "+strings.Join(wrongType, ", "))
		}
		return names, fmt.Errorf("%w: %s: %s (declared: %s)", ErrSchemaMismatch, table,
			strings.Join(detail, "; "), strings.Join(names, ", "))
	}
	return names, nil
}

func readManifest(exportDir string) (*Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(exportDir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("decode manifest.json: %w", err)
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// validate rejects a manifest that cannot describe a replay: the builder would
// otherwise emit a bundle with no rounds, no players or no map.
func (m *Manifest) validate() error {
	if len(m.Players) == 0 {
		return fmt.Errorf("manifest.json declares no players")
	}
	if m.ResolveMapURL() == "" {
		return fmt.Errorf("manifest.json declares no level (level_names_and_times empty)")
	}
	for i, p := range m.Players {
		if p.Subject == "" && p.ActorNetGUID == nil && p.CharacterNetGUID == nil {
			return fmt.Errorf("manifest.json player %d has no subject or net guid", i)
		}
	}
	return nil
}

// openParquet opens path and validates it against the table contract.
func openParquet(path string) (*os.File, *parquet.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	pf, err := parquet.OpenFile(f, st.Size())
	if err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%s: open parquet: %w", filepath.Base(path), err)
	}
	if _, err := validateParquetSchema(path, pf); err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, pf, nil
}

// readParquetRows reads every row of path into []T after validating the file
// against the table contract.
func readParquetRows[T any](path string) ([]T, error) {
	f, _, err := openParquet(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readRowsFrom[T](f)
}

// readParquetRowsIfExists reads an optional table: a missing file yields no
// rows, but a present-but-corrupt file is still an error.
func readParquetRowsIfExists[T any](path string) ([]T, error) {
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return nil, nil
	}
	return readParquetRows[T](path)
}

// readRowsFrom drains an opened parquet file into []T.
func readRowsFrom[T any](f *os.File) ([]T, error) {
	r := parquet.NewGenericReader[T](f)
	defer r.Close()
	var out []T
	for {
		// Allocate a fresh chunk per Read: parquet-go's GenericReader reuses
		// pointer fields inside the slice passed to Read, so reusing buf
		// corrupts previously appended rows.
		buf := make([]T, 4096)
		n, err := r.Read(buf)
		if n > 0 {
			out = append(out, buf[:n]...)
		}
		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		return nil, fmt.Errorf("read parquet: %w", err)
	}
	return out, nil
}
