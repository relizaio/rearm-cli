package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"

	cdx "github.com/CycloneDX/cyclonedx-go"
)

// flatFolder holds what the FLAT folds of one merge collect for the carry rule (FDAW-428
// architecture-3 3.1-3.2): the two alias maps, the bom-refs folded into survivors of two
// different bom-refs, and the carry regions.
type flatFolder struct {
	stderr io.Writer
	// carryAlias[r] = s from carrying folds and folds inside a rebuilt list.
	carryAlias map[string]string
	// plainAlias[r] = s from plain (top-level, nothing carried) folds of two bom-refs; read only
	// for the items of carried entries.
	plainAlias map[string]string
	// ambiguous marks a bom-ref folded into survivors of two different bom-refs.
	ambiguous map[string]bool
	// regions are the top-level survivors of carrying folds, each once.
	regions    []*cdx.Component
	regionSeen map[*cdx.Component]bool
}

func newFlatFolder(stderr io.Writer) *flatFolder {
	return &flatFolder{
		stderr:     stderr,
		carryAlias: make(map[string]string),
		plainAlias: make(map[string]string),
		ambiguous:  make(map[string]bool),
		regionSeen: make(map[*cdx.Component]bool),
	}
}

// foldInto folds duplicate into survivor (key is their fold key). nested is true for a fold
// inside a list that a carrying fold rebuilds.
func (f *flatFolder) foldInto(survivor, duplicate *cdx.Component, key string, nested bool) {
	mergeComponentMetadata(survivor, duplicate, key, f.stderr)

	carrying := duplicate.Components != nil && len(*duplicate.Components) > 0
	if carrying || nested {
		if survivor.BOMRef == "" && duplicate.BOMRef != "" {
			survivor.BOMRef = duplicate.BOMRef
		} else if duplicate.BOMRef != "" && duplicate.BOMRef != survivor.BOMRef {
			f.recordAlias(f.carryAlias, duplicate.BOMRef, survivor.BOMRef)
		}
	} else if duplicate.BOMRef != "" && survivor.BOMRef != "" && duplicate.BOMRef != survivor.BOMRef {
		f.recordAlias(f.plainAlias, duplicate.BOMRef, survivor.BOMRef)
	}

	if !carrying {
		return
	}
	survivor.Components = f.unionChildren(survivor.Components, duplicate.Components)
	if !nested && !f.regionSeen[survivor] {
		f.regionSeen[survivor] = true
		f.regions = append(f.regions, survivor)
	}
}

// recordAlias records r -> s in aliases, and marks r ambiguous when either map already sends r
// to another bom-ref.
func (f *flatFolder) recordAlias(aliases map[string]string, r, s string) {
	for _, m := range []map[string]string{f.carryAlias, f.plainAlias} {
		if prev, ok := m[r]; ok && prev != s {
			f.ambiguous[r] = true
		}
	}
	if _, ok := aliases[r]; !ok {
		aliases[r] = s
	}
}

// unionChildren unites the survivor's nested list kept with the duplicate's list dup: an entry
// whose key (componentKey) is not yet in the result is appended, an entry whose key is there
// folds into the first one (recursively), an entry with neither purl nor bom-ref is kept. The
// result is a new slice: the keyed entries sorted by key, then the keyless ones sorted by their
// JSON encoding.
func (f *flatFolder) unionChildren(kept, dup *[]cdx.Component) *[]cdx.Component {
	type keyedEntry struct {
		key string
		c   *cdx.Component
	}
	index := make(map[string]*cdx.Component)
	var keyed []keyedEntry
	var keyless []*cdx.Component
	for _, list := range []*[]cdx.Component{kept, dup} {
		if list == nil {
			continue
		}
		for i := range *list {
			c := (*list)[i] // a copy: the inputs' arrays are never written
			key := componentKey(&c)
			if key == "" {
				keyless = append(keyless, &c)
				continue
			}
			if first, ok := index[key]; ok {
				f.foldInto(first, &c, key, true)
				continue
			}
			index[key] = &c
			keyed = append(keyed, keyedEntry{key, &c})
		}
	}
	sort.SliceStable(keyed, func(i, j int) bool { return keyed[i].key < keyed[j].key })
	encoded := make([][]byte, len(keyless))
	for i, c := range keyless {
		encoded[i], _ = json.Marshal(c)
	}
	order := make([]int, len(keyless))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return bytes.Compare(encoded[order[i]], encoded[order[j]]) < 0 })

	result := make([]cdx.Component, 0, len(keyed)+len(keyless))
	for _, e := range keyed {
		result = append(result, *e.c)
	}
	for _, i := range order {
		result = append(result, *keyless[i])
	}
	return &result
}

// collectRefs adds the bom-ref of every node of the given trees, at any depth, to into. It walks
// with an explicit stack.
func collectRefs(nodes []*cdx.Component, into map[string]bool) {
	stack := append([]*cdx.Component(nil), nodes...)
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if c.BOMRef != "" {
			into[c.BOMRef] = true
		}
		if c.Components != nil {
			for i := range *c.Components {
				stack = append(stack, &(*c.Components)[i])
			}
		}
	}
}

// repointDependencies re-points what the carry needs (architecture-3 3.2): each input entry
// whose ref resolves into a carry region takes the resolved ref, and its dependsOn and provides
// items are resolved too. Every other entry is passed on as it is. merged is the merged
// top-level component list; with no carrying fold the entries are returned untouched.
func (f *flatFolder) repointDependencies(deps []*cdx.Dependency, merged []cdx.Component) []*cdx.Dependency {
	if len(f.regions) == 0 {
		return deps
	}
	// One set of every bom-ref the merged tree still carries, built once.
	carried := make(map[string]bool)
	top := make([]*cdx.Component, len(merged))
	for i := range merged {
		top[i] = &merged[i]
	}
	collectRefs(top, carried)
	region := make(map[string]bool)
	collectRefs(f.regions, region)

	out := make([]*cdx.Dependency, 0, len(deps))
	for _, dep := range deps {
		if dep == nil {
			out = append(out, dep)
			continue
		}
		ref := f.resolve(dep.Ref, carried, false)
		if !region[ref] {
			out = append(out, dep)
			continue
		}
		moved := &cdx.Dependency{
			Ref:          ref,
			Dependencies: f.resolveItems(dep.Dependencies, dep.Ref, ref, carried),
			Provides:     f.resolveItems(dep.Provides, dep.Ref, ref, carried),
		}
		out = append(out, moved)
	}
	return out
}

// resolveItems resolves each item (resolveItem); an item the re-point turned into the entry's own
// ref is removed, a self edge the input wrote stays.
func (f *flatFolder) resolveItems(items *[]string, oldRef, newRef string, carried map[string]bool) *[]string {
	if items == nil {
		return nil
	}
	out := make([]string, 0, len(*items))
	for _, item := range *items {
		r := f.resolve(item, carried, true)
		if r == newRef && item != oldRef {
			continue
		}
		out = append(out, r)
	}
	return &out
}

// resolve follows the aliases from r and stops at a bom-ref that is ambiguous or still carried
// by a node of the merged tree, at one without an alias, or at one it has already visited.
// resolveRef (items false) follows carryAlias only; resolveItem (items true) follows carryAlias,
// and plainAlias where carryAlias has no entry.
func (f *flatFolder) resolve(r string, carried map[string]bool, items bool) string {
	var visited map[string]bool
	cur := r
	for {
		if f.ambiguous[cur] || carried[cur] {
			return cur
		}
		next, ok := f.carryAlias[cur]
		if !ok && items {
			next, ok = f.plainAlias[cur]
		}
		if !ok {
			return cur
		}
		if visited == nil {
			visited = make(map[string]bool)
		}
		visited[cur] = true
		if visited[next] {
			return cur
		}
		cur = next
	}
}
