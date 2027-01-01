package extract

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/amanmagar/drawctl/pkg/facts"
)

func init() {
	RegisterScanner(&DockerScanner{})
}

// DockerScanner extracts multi-stage build graphs, exposed ports, and entrypoints
// from Dockerfile, Dockerfile.*, and *.Dockerfile manifests.
type DockerScanner struct{}

// Name returns the scanner identifier.
func (s *DockerScanner) Name() string {
	return "docker"
}

type dockerStage struct {
	index      int
	name       string
	alias      string
	baseImage  string
	ports      []string
	copyFrom   []string
	entrypoint string
	cmd        string
}

// Scan parses Dockerfile manifests in sc.Files into sc.Facts.
func (s *DockerScanner) Scan(ctx context.Context, sc *ScanContext) error {
	if sc == nil || sc.Facts == nil {
		return nil
	}

	foundDocker := false
	for _, f := range sc.Files {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if f.IsDir || facts.IsBlockedSecretFile(f.RelPath) {
			continue
		}
		if !isDockerfileName(f.Name) {
			continue
		}

		data, err := sc.ReadFile(f.RelPath)
		if err != nil {
			return err
		}
		foundDocker = true
		demoted := sc.DemotePath != nil && sc.DemotePath(f.RelPath)
		s.parseDockerfile(sc.Facts, f.RelPath, data, demoted)
	}

	if foundDocker {
		sc.Facts.Languages = append(sc.Facts.Languages, "dockerfile")
	}
	return nil
}

func isDockerfileName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "dockerfile" {
		return true
	}
	if strings.HasPrefix(lower, "dockerfile.") {
		return true
	}
	if strings.HasSuffix(lower, ".dockerfile") && len(lower) > len(".dockerfile") {
		return true
	}
	return false
}

func (s *DockerScanner) parseDockerfile(rf *facts.RepoFacts, relPath string, data []byte, demoted bool) {
	lines := joinDockerfileLines(string(data))

	var stages []*dockerStage
	var cur *dockerStage

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		instr, rest := splitInstruction(line)
		switch instr {
		case "FROM":
			baseImage, alias := parseFromInstruction(rest)
			stage := &dockerStage{
				index:     len(stages),
				alias:     alias,
				baseImage: baseImage,
				ports:     []string{},
				copyFrom:  []string{},
			}
			stages = append(stages, stage)
			cur = stage

		case "EXPOSE":
			if cur == nil {
				continue
			}
			for _, tok := range strings.Fields(rest) {
				portSpec := strings.TrimSpace(tok)
				if portSpec == "" {
					continue
				}
				cur.ports = append(cur.ports, portSpec)
			}

		case "COPY", "ADD":
			if cur == nil {
				continue
			}
			if fromRef := parseCopyFromFlag(rest); fromRef != "" {
				cur.copyFrom = append(cur.copyFrom, fromRef)
			}

		case "ENTRYPOINT":
			if cur == nil {
				continue
			}
			cur.entrypoint = parseDockerCommand(rest)

		case "CMD":
			if cur == nil {
				continue
			}
			cur.cmd = parseDockerCommand(rest)
		}
	}

	if len(stages) == 0 {
		return
	}

	aliasToStage := make(map[string]*dockerStage, len(stages))
	for _, st := range stages {
		st.name = resolveDockerStageName(st, len(stages), relPath)
		if st.alias != "" {
			aliasToStage[strings.ToLower(st.alias)] = st
		}
		aliasToStage[strconv.Itoa(st.index)] = st
	}

	depSeen := make(map[string]bool)
	for _, st := range stages {
		dependsOn := make([]string, 0)
		addDep := func(target, kind string) {
			if target == "" || target == st.name {
				return
			}
			dependsOn = append(dependsOn, target)
			key := st.name + "|" + target + "|" + kind
			if depSeen[key] {
				return
			}
			depSeen[key] = true
			rf.Dependencies = append(rf.Dependencies, facts.DependencyEdge{
				From:    st.name,
				To:      target,
				Kind:    kind,
				Path:    relPath,
				Demoted: demoted,
			})
		}

		if prior, ok := aliasToStage[strings.ToLower(st.baseImage)]; ok && prior.index < st.index {
			addDep(prior.name, "docker_stage")
		}
		for _, fromRef := range st.copyFrom {
			if prior, ok := aliasToStage[strings.ToLower(fromRef)]; ok && prior.index < st.index {
				addDep(prior.name, "docker_stage")
			} else {
				addDep(fromRef, "docker_image")
			}
		}

		for _, portSpec := range st.ports {
			proto, portNum := splitDockerPort(portSpec)
			rf.Listeners = append(rf.Listeners, facts.EndpointFact{
				Protocol:  proto,
				Port:      portNum,
				Path:      relPath,
				Component: st.name,
				Demoted:   demoted,
			})
		}

		rf.Workloads = append(rf.Workloads, facts.WorkloadFact{
			Name:       st.name,
			Kind:       "dockerfile",
			Image:      st.baseImage,
			Ports:      slices.Clone(st.ports),
			Networks:   []string{},
			Volumes:    []string{},
			DependsOn:  dependsOn,
			SecretRefs: []string{},
			Path:       relPath,
		})

		entryCmd := combineEntrypointCmd(st.entrypoint, st.cmd)
		if entryCmd != "" {
			rf.Entrypoints = append(rf.Entrypoints, facts.EntrypointFact{
				Name:     entryCmd,
				Kind:     "container",
				Path:     relPath,
				Language: "dockerfile",
				Role:     "service",
				Demoted:  demoted,
			})
		}
	}
}

func joinDockerfileLines(src string) []string {
	rawLines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(rawLines))
	var current strings.Builder
	continuing := false

	for _, raw := range rawLines {
		trimmedRight := strings.TrimRight(raw, " \t")
		trimmed := strings.TrimSpace(trimmedRight)

		if !continuing && (trimmed == "" || strings.HasPrefix(trimmed, "#")) {
			continue
		}
		if continuing && strings.HasPrefix(trimmed, "#") {
			// Dockerfile comments inside line continuations are ignored.
			continue
		}

		hasCont := strings.HasSuffix(trimmedRight, "\\")
		chunk := trimmedRight
		if hasCont {
			chunk = strings.TrimRight(chunk[:len(chunk)-1], " \t")
		}
		if continuing {
			current.WriteByte(' ')
			current.WriteString(strings.TrimLeft(chunk, " \t"))
		} else {
			current.WriteString(chunk)
		}

		if hasCont {
			continuing = true
			continue
		}
		out = append(out, current.String())
		current.Reset()
		continuing = false
	}

	if current.Len() > 0 {
		out = append(out, current.String())
	}
	return out
}

func splitInstruction(line string) (string, string) {
	idx := strings.IndexAny(line, " \t")
	if idx < 0 {
		return strings.ToUpper(line), ""
	}
	return strings.ToUpper(line[:idx]), strings.TrimSpace(line[idx+1:])
}

func parseFromInstruction(rest string) (image string, alias string) {
	fields := strings.Fields(rest)
	idx := 0
	for idx < len(fields) && strings.HasPrefix(fields[idx], "--") {
		idx++
	}
	if idx < len(fields) {
		image = fields[idx]
		idx++
	}
	if idx+1 < len(fields) && strings.EqualFold(fields[idx], "AS") {
		alias = fields[idx+1]
	}
	return image, alias
}

func parseCopyFromFlag(rest string) string {
	for _, tok := range strings.Fields(rest) {
		if !strings.HasPrefix(tok, "--") {
			break
		}
		if len(tok) > len("--from=") && strings.EqualFold(tok[:len("--from=")], "--from=") {
			return tok[len("--from="):]
		}
	}
	return ""
}

func parseDockerCommand(rest string) string {
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		var parts []string
		if err := json.Unmarshal([]byte(trimmed), &parts); err == nil && len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	return strings.Join(strings.Fields(trimmed), " ")
}

func combineEntrypointCmd(entrypoint, cmd string) string {
	switch {
	case entrypoint != "" && cmd != "":
		return entrypoint + " " + cmd
	case entrypoint != "":
		return entrypoint
	default:
		return cmd
	}
}

func splitDockerPort(spec string) (proto, port string) {
	proto = "tcp"
	port = spec
	if idx := strings.IndexByte(spec, '/'); idx >= 0 {
		port = spec[:idx]
		if p := strings.ToLower(strings.TrimSpace(spec[idx+1:])); p != "" {
			proto = p
		}
	}
	return proto, port
}

func resolveDockerStageName(st *dockerStage, totalStages int, relPath string) string {
	if st.alias != "" {
		return st.alias
	}
	if totalStages == 1 {
		base := path.Base(relPath)
		lower := strings.ToLower(base)
		if strings.HasSuffix(lower, ".dockerfile") {
			return strings.TrimSuffix(base, path.Ext(base))
		}
		if strings.HasPrefix(lower, "dockerfile.") {
			return strings.TrimPrefix(lower, "dockerfile.")
		}
		dir := path.Dir(relPath)
		if dir != "." {
			return path.Base(dir)
		}
		return "dockerfile"
	}
	return fmt.Sprintf("stage-%d", st.index)
}
