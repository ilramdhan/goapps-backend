package kyp

import (
	"sort"
	"strings"
)

// ValidateGraph checks the graph rules of PRD F3.4 on normalized materials and steps:
//   - ref_key unique among materials, label unique among steps (case-insensitive);
//   - every input refers to a material or step of the same revision;
//   - the step graph has no cycle (a step feeding itself included);
//   - exactly one final step (consumed by no other step), which feeds the packing;
//   - KD-11: every material source is a material of the same revision, and the material
//     graph (material -> its sources) has no cycle. The step rules above are unchanged.
//
// A revision without steps passes: CreateKyp starts with an empty DRAFT, and the
// one-final-step rule only applies once there is a process to end in.
func ValidateGraph(materials []Material, steps []Step) error {
	matKeys, err := materialKeys(materials)
	if err != nil {
		return err
	}
	if err := validateMaterialSources(materials); err != nil {
		return err
	}
	labels, err := stepLabels(steps)
	if err != nil {
		return err
	}
	g, err := buildEdges(steps, matKeys, labels)
	if err != nil {
		return err
	}
	if cyc := g.findCycle(); cyc != nil {
		names := make([]string, len(cyc))
		for k, idx := range cyc {
			names[k] = steps[idx].Label
		}
		return invalidf(ErrCycle, "%s", strings.Join(names, " -> "))
	}
	return checkSingleFinal(steps, g.consumed)
}

func materialKeys(materials []Material) (map[string]bool, error) {
	keys := make(map[string]bool, len(materials))
	for _, m := range materials {
		k := strings.ToLower(m.RefKey)
		if keys[k] {
			return nil, invalidf(ErrDuplicateRefKey, "material ref_key %q", m.RefKey)
		}
		keys[k] = true
	}
	return keys, nil
}

func stepLabels(steps []Step) (map[string]int, error) {
	labels := make(map[string]int, len(steps))
	for i, s := range steps {
		k := strings.ToUpper(s.Label)
		if _, dup := labels[k]; dup {
			return nil, invalidf(ErrDuplicateLabel, "step label %q", s.Label)
		}
		labels[k] = i
	}
	return labels, nil
}

// validateMaterialSources checks the material graph of KD-11: each source refers to a
// material of the revision, and following sources never leads back to the same material.
// The cycle search reuses the step DFS on a graph indexed by material.
func validateMaterialSources(materials []Material) error {
	index := make(map[string]int, len(materials))
	for i, m := range materials {
		index[strings.ToLower(m.RefKey)] = i
	}
	g := &stepGraph{edges: make([][]int, len(materials))}
	for i, m := range materials {
		for _, src := range m.Sources {
			j, ok := index[strings.ToLower(src.SourceRef)]
			if !ok {
				return invalidf(ErrUnknownReference, "material %s: source material %q", m.RefKey, src.SourceRef)
			}
			g.edges[i] = append(g.edges[i], j)
		}
	}
	if cyc := g.findCycle(); cyc != nil {
		names := make([]string, len(cyc))
		for k, idx := range cyc {
			names[k] = materials[idx].RefKey
		}
		return invalidf(ErrCycle, "materials %s", strings.Join(names, " -> "))
	}
	return nil
}

// stepGraph holds, per step index, the steps it consumes, and whether each step feeds another.
type stepGraph struct {
	edges    [][]int
	consumed []bool
}

func buildEdges(steps []Step, matKeys map[string]bool, labels map[string]int) (*stepGraph, error) {
	g := &stepGraph{edges: make([][]int, len(steps)), consumed: make([]bool, len(steps))}
	for i, s := range steps {
		for _, in := range s.Inputs {
			j, err := resolveInput(s.Label, in, matKeys, labels)
			if err != nil {
				return nil, err
			}
			if j >= 0 {
				g.edges[i] = append(g.edges[i], j)
				g.consumed[j] = true
			}
		}
	}
	return g, nil
}

// resolveInput checks one input exists; it returns the source step index, or -1 for a material.
func resolveInput(label string, in StepInput, matKeys map[string]bool, labels map[string]int) (int, error) {
	switch in.SourceType {
	case SourceMaterial:
		if !matKeys[strings.ToLower(in.SourceRef)] {
			return 0, invalidf(ErrUnknownReference, "step %s: material %q", label, in.SourceRef)
		}
		return -1, nil
	case SourceStep:
		j, ok := labels[strings.ToUpper(in.SourceRef)]
		if !ok {
			return 0, invalidf(ErrUnknownReference, "step %s: step %q", label, in.SourceRef)
		}
		return j, nil
	default:
		return 0, invalidf(ErrInvalidContent, "step %s: input source type must be MATERIAL or STEP", label)
	}
}

func checkSingleFinal(steps []Step, consumed []bool) error {
	if len(steps) == 0 {
		return nil
	}
	finals := make([]string, 0, 1)
	for i, s := range steps {
		if !consumed[i] {
			finals = append(finals, s.Label)
		}
	}
	if len(finals) != 1 {
		sort.Strings(finals)
		return invalidf(ErrNotOneFinalStep, "found %d final steps [%s]", len(finals), strings.Join(finals, ", "))
	}
	return nil
}

// DFS colors for cycle detection.
const (
	unvisited = iota
	onStack
	done
)

// cycleFinder is the DFS state of stepGraph.findCycle.
type cycleFinder struct {
	g     *stepGraph
	color []int
	stack []int
}

// findCycle returns the step indexes of the first cycle found (first index repeated at the end), or nil.
func (g *stepGraph) findCycle() []int {
	f := &cycleFinder{g: g, color: make([]int, len(g.edges)), stack: make([]int, 0, len(g.edges))}
	for i := range g.edges {
		if f.color[i] != unvisited {
			continue
		}
		if c := f.visit(i); c != nil {
			return c
		}
	}
	return nil
}

func (f *cycleFinder) visit(i int) []int {
	f.color[i] = onStack
	f.stack = append(f.stack, i)
	for _, j := range f.g.edges[i] {
		if f.color[j] == onStack {
			return f.cycleTo(j)
		}
		if f.color[j] == unvisited {
			if c := f.visit(j); c != nil {
				return c
			}
		}
	}
	f.stack = f.stack[:len(f.stack)-1]
	f.color[i] = done
	return nil
}

// cycleTo returns the stack slice from j to the top, closed with j.
func (f *cycleFinder) cycleTo(j int) []int {
	for k, v := range f.stack {
		if v == j {
			return append(append([]int{}, f.stack[k:]...), j)
		}
	}
	return []int{j, j}
}

// FinalStepLabel returns the label of the step that feeds the packing, or "" when
// the revision has no step. Call on a validated graph.
func FinalStepLabel(steps []Step) string {
	consumed := make(map[string]bool, len(steps))
	for _, s := range steps {
		for _, in := range s.Inputs {
			if in.SourceType == SourceStep {
				consumed[strings.ToUpper(in.SourceRef)] = true
			}
		}
	}
	for _, s := range steps {
		if !consumed[strings.ToUpper(s.Label)] {
			return s.Label
		}
	}
	return ""
}
