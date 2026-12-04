package vrf

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// Ground-volume cell extraction, ported from
// vrfkit/tools/extract_ground_volumes.py: a Patch_* actor's
// GroundVolumeComponent replicates its cells as a FastArray (FragmentInfo) whose
// item layout the replay declares in its manifest / checkpoint export tables.
const (
	groundVolumeClassGroup = "/Script/DynamicVolume.GroundVolumeComponent"
	groundVolumeCNCGroup   = groundVolumeClassGroup + "_ClassNetCache"
	unresolvedCNCPayload   = "__vrfkit_unresolved_class_net_cache_payload__"
	repLayoutTail          = "__vrfkit_unparsed_rep_layout_tail__"
	patchVolumeRoute       = "PatchVolume"
)

var (
	fragmentInfoIdentity = gvIdentity{name: "FragmentInfo", checksum: 2225407835}
	gvMembers            = map[gvIdentity]gvSpec{
		{name: "253", checksum: 1175316786}:                       {scalar: gvInt32, width: 32},
		{name: "bIsActive", checksum: 518428974}:                  {scalar: gvBool, width: 1},
		{name: "Status", checksum: 2380676387}:                    {scalar: gvUint, width: 3},
		{name: "ExteriorSegments", checksum: 3326329067}:          {array: map[gvIdentity]gvSpec{{name: "Begin", checksum: 3658211664}: {scalar: gvUint, width: 8}, {name: "End", checksum: 1988330146}: {scalar: gvUint, width: 8}}},
		{name: "ConvexHullPoints", checksum: 3039966384}:          {array: map[gvIdentity]gvSpec{{name: "ConvexHullPoints", checksum: 2749781999}: {scalar: gvVector3d, width: 192}}},
		{name: "ConvexHullCeilings", checksum: 3975907906}:        {array: map[gvIdentity]gvSpec{{name: "ConvexHullCeilings", checksum: 1547370894}: {scalar: gvFloat32, width: 32}}},
		{name: "ConvexHullTravelDistances", checksum: 1031017464}: {array: map[gvIdentity]gvSpec{{name: "ConvexHullTravelDistances", checksum: 1566128181}: {scalar: gvFloat32, width: 32}}},
		{name: "TJunctions", checksum: 1038854951}:                {untyped: true, width: 16},
		{name: "X", checksum: 2123226522}:                         {scalar: gvInt32, width: 32},
		{name: "Y", checksum: 2134384775}:                         {scalar: gvInt32, width: 32},
		{name: "TravelDistance", checksum: 956522941}:             {scalar: gvFloat32, width: 32},
		{name: "Ceiling", checksum: 1959526051}:                   {scalar: gvFloat32, width: 32},
		{name: "Floor", checksum: 3454040167}:                     {scalar: gvFloat32, width: 32},
	}
	gvElementIdentities = buildElementIdentities()
	gvMaxArrayCount     = uint64(4096)
	maxBitsPerWindow    = 1 << 22
)

type gvScalarKind int

const (
	gvInt32 gvScalarKind = iota
	gvUint
	gvBool
	gvFloat32
	gvVector3d
)

// gvIdentity is a declared (name, compatible checksum) member identity; handles
// move between builds, identities do not.
type gvIdentity struct {
	name     string
	checksum int64
}

// gvSpec is one declared member's wire type.
type gvSpec struct {
	scalar  gvScalarKind
	width   int
	untyped bool
	array   map[gvIdentity]gvSpec
}

func buildElementIdentities() map[gvIdentity]bool {
	out := make(map[gvIdentity]bool, 8)
	for _, spec := range gvMembers {
		for id := range spec.array {
			out[id] = true
		}
	}
	return out
}

// gvSchema is one replay's declarations for the component and its ClassNetCache.
type gvSchema struct {
	members  map[int64]gvIdentity
	cnc      map[int64]gvIdentity
	cncSlots int
	err      string
}

func (s *gvSchema) itemIdentities() map[gvIdentity]bool {
	out := make(map[gvIdentity]bool, len(s.members))
	for _, id := range s.members {
		if _, ok := gvMembers[id]; ok {
			out[id] = true
		}
	}
	return out
}

var (
	errGVTruncated          = errors.New("truncated")
	errGVPayloadOverrun     = errors.New("payload_overrun")
	errGVPackedOverflow     = errors.New("packed_overflow")
	errGVPackedUnterminated = errors.New("packed_unterminated")
)

// bitReader is a bounded LSB-first bit reader (vrfkit's wire_bits.Bits).
type bitReader struct {
	raw []byte
	pos int
	end int
}

func newBitReader(raw []byte, bitCount int) (*bitReader, bool) {
	if bitCount < 0 || len(raw) != (bitCount+7)/8 {
		return nil, false
	}
	return &bitReader{raw: raw, pos: 0, end: bitCount}, true
}

func (b *bitReader) remaining() int { return b.end - b.pos }

func (b *bitReader) read(width int) (uint64, error) {
	if width < 0 || width > 64 || width > b.remaining() {
		return 0, errGVTruncated
	}
	var v uint64
	for i := 0; i < width; i++ {
		p := b.pos + i
		bit := (b.raw[p>>3] >> uint(p&7)) & 1
		v |= uint64(bit) << uint(i)
	}
	b.pos += width
	return v, nil
}

func (b *bitReader) take(width int) (*bitReader, error) {
	if width < 0 || width > b.remaining() {
		return nil, errGVPayloadOverrun
	}
	sub := &bitReader{raw: b.raw, pos: b.pos, end: b.pos + width}
	b.pos += width
	return sub, nil
}

func (b *bitReader) i32() (int32, error) {
	v, err := b.read(32)
	if err != nil {
		return 0, err
	}
	return int32(uint32(v)), nil
}

func (b *bitReader) packed() (uint64, error) {
	var value uint64
	for index := 0; index < 5; index++ {
		bv, err := b.read(8)
		if err != nil {
			return 0, err
		}
		if index == 4 && bv>>1 > 15 {
			return 0, errGVPackedOverflow
		}
		value |= (bv >> 1) << uint(7*index)
		if bv&1 == 0 {
			return value, nil
		}
	}
	return 0, errGVPackedUnterminated
}

// serializeInt matches Unreal's FBitReader::SerializeInt: it reads bits LSB
// first while value+mask < valueMax.
func (b *bitReader) serializeInt(valueMax int) (uint64, error) {
	if valueMax < 2 {
		return 0, errors.New("serialize_int_max")
	}
	var value uint64
	mask := uint64(1)
	for int(value)+int(mask) < valueMax {
		bit, err := b.read(1)
		if err != nil {
			return 0, err
		}
		if bit != 0 {
			value |= mask
		}
		mask <<= 1
	}
	return value, nil
}

// gvDecodedItem is one changed FragmentInfo item.
type gvDecodedItem struct {
	itemID     int32
	entryIndex int
	fields     map[string]any
}

// gvEntry is one FastArray window entry.
type gvEntry struct {
	deleted []int32
	changed int32
}

func gvReadScalar(payload *bitReader, spec gvSpec) (any, error) {
	switch spec.scalar {
	case gvBool:
		v, err := payload.read(1)
		return v != 0, err
	case gvUint:
		v, err := payload.read(spec.width)
		return int64(v), err
	case gvInt32:
		v, err := payload.i32()
		return int64(v), err
	case gvFloat32:
		bits, err := payload.read(32)
		if err != nil {
			return nil, err
		}
		f := float64(math.Float32frombits(uint32(bits)))
		if !isFinite(f) {
			return nil, errors.New("nonfinite_value")
		}
		return f, nil
	case gvVector3d:
		out := make([]float64, 3)
		for i := 0; i < 3; i++ {
			bits, err := payload.read(64)
			if err != nil {
				return nil, err
			}
			f := math.Float64frombits(bits)
			if !isFinite(f) {
				return nil, errors.New("nonfinite_value")
			}
			out[i] = f
		}
		return out, nil
	}
	return nil, errors.New("unknown_kind")
}

// gvMemberStream reads members until the zero handle.
func gvMemberStream(bits *bitReader, schema *gvSchema, allowed map[gvIdentity]gvSpec) (map[gvIdentity]any, error) {
	out := make(map[gvIdentity]any, len(allowed))
	for {
		encoded, err := bits.packed()
		if err != nil {
			return nil, err
		}
		if encoded == 0 {
			return out, nil
		}
		identity, ok := schema.members[int64(encoded-1)]
		if !ok {
			return nil, errors.New("undeclared_member_handle")
		}
		spec, ok := allowed[identity]
		if !ok {
			return nil, errors.New("unrecognized_member")
		}
		if _, dup := out[identity]; dup {
			return nil, errors.New("duplicate_member")
		}
		width, err := bits.packed()
		if err != nil {
			return nil, err
		}
		if width > uint64(bits.remaining()) {
			return nil, errGVPayloadOverrun
		}
		payload, err := bits.take(int(width))
		if err != nil {
			return nil, err
		}
		switch {
		case spec.array != nil:
			arr, err := gvReadArray(payload, schema, identity, spec)
			if err != nil {
				return nil, err
			}
			out[identity] = arr
		case spec.untyped:
			if int(width) != spec.width {
				return nil, errors.New("member_width_mismatch")
			}
			raw, err := payload.read(spec.width)
			if err != nil {
				return nil, err
			}
			out[identity] = raw
		default:
			if int(width) != spec.width {
				return nil, errors.New("member_width_mismatch")
			}
			v, err := gvReadScalar(payload, spec)
			if err != nil {
				return nil, err
			}
			out[identity] = v
		}
		if payload.remaining() != 0 {
			return nil, errors.New("unconsumed_member")
		}
	}
}

// gvReadArray reads a replicated dynamic array. Every measured array is sent
// whole and in order.
func gvReadArray(bits *bitReader, schema *gvSchema, identity gvIdentity, spec gvSpec) ([]any, error) {
	count, err := bits.packed()
	if err != nil {
		return nil, err
	}
	if count > gvMaxArrayCount {
		return nil, errors.New("array_count_bounds")
	}
	elements := make([]any, 0, count)
	for {
		encoded, err := bits.packed()
		if err != nil {
			return nil, err
		}
		if encoded == 0 {
			break
		}
		index := encoded - 1
		if index >= count {
			return nil, errors.New("array_index_bounds")
		}
		if int(index) != len(elements) {
			return nil, errors.New("array_index_order")
		}
		members, err := gvMemberStream(bits, schema, spec.array)
		if err != nil {
			return nil, err
		}
		if len(members) != len(spec.array) {
			return nil, errors.New("partial_element")
		}
		if len(spec.array) == 1 {
			var onlyID gvIdentity
			for id := range spec.array {
				onlyID = id
			}
			if onlyID.name == identity.name {
				elements = append(elements, members[onlyID])
				continue
			}
		}
		row := make(map[string]any, len(members))
		for id, v := range members {
			row[id.name] = v
		}
		elements = append(elements, row)
	}
	if uint64(len(elements)) != count {
		return nil, errors.New("partial_array")
	}
	if bits.remaining() != 0 {
		return nil, errors.New("unconsumed_array")
	}
	return elements, nil
}

// gvFastArrayHeader reads the FastArray support bit and header.
func gvFastArrayHeader(bits *bitReader) (arrayKey, baseKey int32, deleted []int32, changed int32, err error) {
	support, err := bits.read(1)
	if err != nil {
		return 0, 0, nil, 0, err
	}
	if support != 1 {
		return 0, 0, nil, 0, errors.New("unsupported_support_bit")
	}
	if arrayKey, err = bits.i32(); err != nil {
		return
	}
	if baseKey, err = bits.i32(); err != nil {
		return
	}
	deletes, err := bits.i32()
	if err != nil {
		return
	}
	if changed, err = bits.i32(); err != nil {
		return
	}
	if deletes < 0 || changed < 0 {
		return 0, 0, nil, 0, errors.New("negative_count")
	}
	// A deleted ID is 32 bits; a changed item at least 32 + 8.
	if int64(deletes)*32+int64(changed)*40 > int64(bits.remaining()) {
		return 0, 0, nil, 0, errors.New("count_bounds")
	}
	deleted = make([]int32, 0, deletes)
	for i := int32(0); i < deletes; i++ {
		id, err := bits.i32()
		if err != nil {
			return 0, 0, nil, 0, err
		}
		deleted = append(deleted, id)
	}
	return arrayKey, baseKey, deleted, changed, nil
}

// gvDecodeWindow fully consumes one FragmentInfo window or rejects it.
func gvDecodeWindow(raw []byte, bitCount int, schema *gvSchema) ([]gvEntry, []gvDecodedItem, error) {
	if schema.err != "" {
		return nil, nil, errors.New(schema.err)
	}
	bits, ok := newBitReader(raw, bitCount)
	if !ok {
		return nil, nil, errors.New("invalid_window")
	}
	if bits.remaining() == 0 {
		return nil, nil, errors.New("empty_window")
	}
	if bitCount > maxBitsPerWindow {
		return nil, nil, errors.New("window_too_large")
	}
	var entries []gvEntry
	var items []gvDecodedItem
	for bits.remaining() > 0 {
		slotMax := schema.cncSlots
		if slotMax < 2 {
			slotMax = 2
		}
		handle, err := bits.serializeInt(slotMax)
		if err != nil {
			return nil, nil, err
		}
		identity, ok := schema.cnc[int64(handle)]
		if !ok {
			return nil, nil, errors.New("undeclared_cnc_handle")
		}
		if identity != fragmentInfoIdentity {
			return nil, nil, errors.New("unrecognized_cnc_field")
		}
		width, err := bits.packed()
		if err != nil {
			return nil, nil, fmt.Errorf("handle:%w", err)
		}
		if width > uint64(bits.remaining()) {
			return nil, nil, errGVPayloadOverrun
		}
		body, err := bits.take(int(width))
		if err != nil {
			return nil, nil, err
		}
		_, _, deleted, changed, err := gvFastArrayHeader(body)
		if err != nil {
			return nil, nil, err
		}
		entryIndex := len(entries)
		entries = append(entries, gvEntry{deleted: deleted, changed: changed})
		for i := int32(0); i < changed; i++ {
			itemID, err := body.i32()
			if err != nil {
				return nil, nil, err
			}
			members, err := gvMemberStream(body, schema, gvMembers)
			if err != nil {
				return nil, nil, err
			}
			fields := make(map[string]any, len(members))
			for id, v := range members {
				fields[id.name] = v
			}
			items = append(items, gvDecodedItem{itemID: itemID, fields: fields, entryIndex: entryIndex})
		}
		if body.remaining() != 0 {
			return nil, nil, errors.New("unconsumed_entry")
		}
	}
	return entries, items, nil
}

// loadGroundVolumeSchema builds the union of the manifest and checkpoint
// declarations of both GroundVolumeComponent groups.
func loadGroundVolumeSchema(exportDir string, manifest *Manifest) *gvSchema {
	schema := &gvSchema{members: map[int64]gvIdentity{}, cnc: map[int64]gvIdentity{}}
	declared := map[string]map[int64]gvIdentity{groundVolumeClassGroup: schema.members, groundVolumeCNCGroup: schema.cnc}
	conflict := false
	add := func(group string, handle int64, identity gvIdentity) {
		m, ok := declared[group]
		if !ok {
			return
		}
		// vrfkit writes compatible_checksum as a u32 CRC: the manifest carries
		// it as an unsigned JSON number while checkpoint_export_fields stores
		// it as int32, so both are normalised to the same u32 bit pattern.
		identity.checksum = int64(uint32(identity.checksum))
		if seen, exists := m[handle]; exists {
			if seen != identity {
				conflict = true
			}
			return
		}
		m[handle] = identity
	}
	if manifest != nil {
		for _, g := range manifest.NetFieldExportGroups {
			if _, ok := declared[g.Path]; !ok {
				continue
			}
			for _, f := range g.Fields {
				add(g.Path, f.Handle, gvIdentity{name: f.Name, checksum: f.CompatibleChecksum})
			}
		}
	}
	groups, err := readParquetRowsIfExists[CheckpointExportGroupRow](filepath.Join(exportDir, "checkpoint_export_groups.parquet"))
	if err == nil && len(groups) > 0 {
		type groupKey struct{ checkpoint, pathName int64 }
		wanted := make(map[groupKey]string, len(groups))
		slots := map[int64]bool{}
		for _, g := range groups {
			if _, ok := declared[g.GroupPath]; !ok {
				continue
			}
			wanted[groupKey{g.CheckpointIndex, g.PathNameIndex}] = g.GroupPath
			if g.GroupPath == groundVolumeCNCGroup {
				slots[g.DeclaredSlots] = true
			}
		}
		if len(wanted) > 0 {
			fields, ferr := readParquetRowsIfExists[CheckpointExportFieldRow](filepath.Join(exportDir, "checkpoint_export_fields.parquet"))
			if ferr == nil {
				for _, f := range fields {
					group, ok := wanted[groupKey{f.CheckpointIndex, f.PathNameIndex}]
					if !ok {
						continue
					}
					add(group, f.Handle, gvIdentity{name: f.RenderedName, checksum: f.CompatibleChecksum})
				}
			}
		}
		switch len(slots) {
		case 0:
			schema.err = "cnc_slots_undeclared"
		case 1:
			for s := range slots {
				schema.cncSlots = int(s)
			}
		default:
			schema.err = "cnc_slots_conflict"
		}
	} else {
		schema.err = "cnc_slots_undeclared"
	}
	if conflict {
		schema.err = "declaration_conflict"
	}
	return schema
}

// groundVolumeSnapshot is a per-actor cell polygon snapshot.
type groundVolumeSnapshot struct {
	t        int64
	polygons [][][]float64
}

// extractGroundVolumes ports vlrr's GroundVolumes block: decode every
// FragmentInfo window, accumulate the live cell polygons per component, and
// emit one bundle instance per component with its snapshots.
func extractGroundVolumes(
	fields []FieldRow,
	actors []ActorRow,
	netGUIDs []NetGUIDRow,
	rounds []replay.Round,
	manifest *Manifest,
	exportDir string,
	meta *assets.Metadata,
	players []replay.Player,
	pawnToSlot map[int64]int,
) []replay.GroundVolumeInstance {
	schema := loadGroundVolumeSchema(exportDir, manifest)
	if schema.err != "" {
		return nil
	}
	pathOf := make(map[int64]string, len(netGUIDs))
	for _, ng := range netGUIDs {
		if ng.Path != nil && *ng.Path != "" {
			pathOf[ng.NetGUID] = *ng.Path
		}
	}
	openClose := make(map[int64][3]any, 64) // guid -> openMs, closeMs, classPath
	for _, a := range actors {
		switch a.Event {
		case "open":
			if _, exists := openClose[a.ActorNetGUID]; !exists {
				openClose[a.ActorNetGUID] = [3]any{a.TimeMs, nil, a.ClassPath}
			}
		case "close":
			if rec, exists := openClose[a.ActorNetGUID]; exists && rec[1] == nil {
				rec[1] = a.TimeMs
				openClose[a.ActorNetGUID] = rec
			}
		}
	}
	ownerClasses := map[int64]string{}
	for _, a := range actors {
		if a.Event == "open" && a.ClassPath != "" {
			if _, exists := ownerClasses[a.ActorNetGUID]; !exists {
				ownerClasses[a.ActorNetGUID] = a.ClassPath
			}
		}
	}

	cellsByActor := make(map[int64]map[int32][][]float64, 32)
	snapsByActor := make(map[int64][]groundVolumeSnapshot, 32)
	hadCells := make(map[int64]bool, 32)
	for i := range fields {
		f := &fields[i]
		if f.FieldName != unresolvedCNCPayload && f.FieldName != repLayoutTail {
			continue
		}
		group := ""
		if f.GroupPath != nil {
			group = *f.GroupPath
		}
		if group != groundVolumeClassGroup && group != patchVolumeRoute {
			continue
		}
		if f.RawBits == nil || f.BitCount == nil || *f.BitCount <= 0 {
			continue
		}
		entries, items, err := gvDecodeWindow(f.RawBits, int(*f.BitCount), schema)
		if err != nil {
			continue
		}
		ag := f.ActorNetGUID
		cells := cellsByActor[ag]
		if cells == nil {
			cells = map[int32][][]float64{}
			cellsByActor[ag] = cells
		}
		for _, e := range entries {
			for _, del := range e.deleted {
				delete(cells, del)
			}
		}
		for _, it := range items {
			pts, ok := it.fields["ConvexHullPoints"].([]any)
			if !ok || len(pts) == 0 {
				continue
			}
			poly := make([][]float64, 0, len(pts))
			for _, p := range pts {
				v, ok := p.([]float64)
				if !ok || len(v) < 2 {
					continue
				}
				poly = append(poly, []float64{round1(v[0]), round1(v[1])})
			}
			if len(poly) > 0 {
				cells[it.itemID] = poly
			}
		}
		if len(cells) > 0 {
			hadCells[ag] = true
			merged := make([][][]float64, 0, len(cells))
			ids := make([]int32, 0, len(cells))
			for id := range cells {
				ids = append(ids, id)
			}
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			for _, id := range ids {
				merged = append(merged, cells[id])
			}
			snapsByActor[ag] = append(snapsByActor[ag], groundVolumeSnapshot{t: f.TimeMs, polygons: merged})
		} else if hadCells[ag] {
			hadCells[ag] = false
			snapsByActor[ag] = append(snapsByActor[ag], groundVolumeSnapshot{t: f.TimeMs, polygons: nil})
		}
	}

	slotStart := make(map[int]string, len(players))
	slotAgent := make(map[int]string, len(players))
	for _, p := range players {
		slotStart[p.Slot] = p.StartTeam
		slotAgent[p.Slot] = strings.ToLower(p.DeveloperName)
	}
	teamAt := func(slot *int, rIdx int) *string {
		if slot == nil || rIdx < 0 || rIdx >= len(rounds) {
			return nil
		}
		team := "defender"
		if slotStart[*slot] == rounds[rIdx].AttackerStartTeam {
			team = "attacker"
		}
		return &team
	}
	// Owner slots come from the same owner fields the ability builder reads.
	ownerSlot := make(map[int64]int, 32)
	for i := range fields {
		f := &fields[i]
		if f.FieldName != "CreatedByCharacter" && f.FieldName != "Instigator" && f.FieldName != "Owner" {
			continue
		}
		v, ok := fieldInt(f)
		if !ok || v == 0 {
			continue
		}
		if _, exists := ownerSlot[f.ActorNetGUID]; exists {
			continue
		}
		if s, ok := pawnToSlot[v]; ok {
			ownerSlot[f.ActorNetGUID] = s
		}
	}

	guids := make([]int64, 0, len(snapsByActor))
	for g := range snapsByActor {
		guids = append(guids, g)
	}
	sort.Slice(guids, func(i, j int) bool { return guids[i] < guids[j] })
	out := make([]replay.GroundVolumeInstance, 0, len(guids))
	for _, ag := range guids {
		snaps := snapsByActor[ag]
		var openMs int64
		var closeMs *int64
		cp := ""
		if rec, ok := openClose[ag]; ok {
			openMs = rec[0].(int64)
			if v, ok := rec[1].(int64); ok {
				closeMs = &v
			}
			cp = rec[2].(string)
		} else {
			openMs = snaps[0].t
		}
		if cp == "" {
			cp = ownerClasses[ag]
		}
		gmeta := classifyGroundVolume(cp, meta)
		rIdx := roundIndexForTime(rounds, openMs)
		var slotPtr *int
		if s, ok := ownerSlot[ag]; ok {
			s := s
			slotPtr = &s
		}
		effClose := closeMs
		if effClose == nil && rIdx >= 0 && rIdx < len(rounds) {
			end := rounds[rIdx].EndMs
			effClose = &end
		}
		var icon *string
		if meta != nil {
			dev := agentDevFromClass(cp)
			if dev == "" && slotPtr != nil {
				dev = slotAgent[*slotPtr]
			}
			if ag, ok := meta.AgentsByDev[dev]; ok {
				if gmeta.abilitySlot != nil {
					if entry, ok := ag.Abilities[*gmeta.abilitySlot]; ok && entry.IconPath != nil {
						icon = entry.IconPath
					}
				}
			}
		}
		bundleSnaps := make([]replay.GroundVolumeSnapshot, 0, len(snaps))
		for _, s := range snaps {
			bundleSnaps = append(bundleSnaps, replay.GroundVolumeSnapshot{T: s.t, Polygons: s.polygons})
		}
		out = append(out, replay.GroundVolumeInstance{
			ID:          fmt.Sprintf("gv_%d", ag),
			Round:       rIdx,
			Slot:        slotPtr,
			Team:        teamAt(slotPtr, rIdx),
			ClassPath:   cp,
			Name:        gmeta.name,
			Category:    gmeta.category,
			Color:       gmeta.color,
			AbilitySlot: gmeta.abilitySlot,
			IconPath:    icon,
			SpawnMs:     openMs,
			CloseMs:     effClose,
			Snapshots:   bundleSnaps,
		})
	}
	return out
}

type groundMeta struct {
	name        string
	category    string
	color       string
	abilitySlot *string
}

// classifyGroundVolume ports ability_catalog.classify_ground_volume.
func classifyGroundVolume(cp string, meta *assets.Metadata) groundMeta {
	if rule, ok := classifyAbilityActor(cp, meta); ok {
		return groundMeta{name: rule.Name, category: rule.Category, color: rule.Color, abilitySlot: rule.AbilitySlot}
	}
	low := strings.ToLower(cp)
	slotHint := inferAbilitySlotCode(cp)
	var slotPtr *string
	if slotHint != "" {
		s := slotHint
		slotPtr = &s
	}
	switch {
	case strings.Contains(low, "slow"):
		return groundMeta{name: "Slow Zone", category: "slow", color: "#eab308", abilitySlot: slotPtr}
	case strings.Contains(low, "molotov"), strings.Contains(low, "fire"),
		strings.Contains(low, "decay"), strings.Contains(low, "nanoswarm"), strings.Contains(low, "bite"):
		return groundMeta{name: "Damage Zone", category: "molly", color: "#f97316", abilitySlot: slotPtr}
	}
	return groundMeta{name: "Area Zone", category: "other", color: "#a855f7", abilitySlot: slotPtr}
}
