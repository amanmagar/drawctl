package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/amanmagar/drawctl/pkg/facts"
)

func init() {
	RegisterScanner(&TSScanner{})
}

// TSScanner extracts TypeScript workspace, package, entrypoint, export,
// interface, internal dependency, listener/dialer, and process.env key facts
// using pure-Go lexical/structural analysis without CGO or external binaries.
type TSScanner struct{}

// Name returns the scanner identifier.
func (s *TSScanner) Name() string {
	return "typescript"
}

type tsPackageJSON struct {
	Name            string            `json:"name"`
	Version         string            `json:"version"`
	Private         bool              `json:"private"`
	Main            string            `json:"main"`
	Module          string            `json:"module"`
	Types           string            `json:"types"`
	Bin             json.RawMessage   `json:"bin"`
	Exports         json.RawMessage   `json:"exports"`
	Scripts         map[string]string `json:"scripts"`
	Workspaces      json.RawMessage   `json:"workspaces"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
	PeerDeps        map[string]string `json:"peerDependencies"`
	OptionalDeps    map[string]string `json:"optionalDependencies"`
}

type tsConfigJSON struct {
	Extends         string `json:"extends"`
	CompilerOptions struct {
		RootDir string              `json:"rootDir"`
		OutDir  string              `json:"outDir"`
		BaseURL string              `json:"baseUrl"`
		Paths   map[string][]string `json:"paths"`
	} `json:"compilerOptions"`
}

type tsManifestInfo struct {
	dir             string
	relPath         string
	name            string
	version         string
	raw             tsPackageJSON
	workspaces      []string
	isWorkspaceRoot bool
	isWorkspaceMem  bool
	rootDir         string
	outDir          string
	baseURL         string
	paths           map[string][]string
}

type tsConfigInfo struct {
	dir     string
	relPath string
	rootDir string
	outDir  string
	baseURL string
	paths   map[string][]string
}

type tsSourceFile struct {
	entry     FileEntry
	dir       string
	isDemoted bool
	reason    string
	src       []byte
	clean     string
	masked    string
}

type tsPkgAcc struct {
	dir             string
	pkgName         string
	importPath      string
	hasNonTestFiles bool
	hasTestFiles    bool
	hasListener     bool
	hasWorker       bool
	hasCLI          bool
	exports         map[string]bool
	files           []tsSourceFile
}

var (
	reTSImportFrom = regexp.MustCompile(`(?m)\b(?:import|export)\s+(?:type\s+)?[^;"']*?\s+from\s+["']([^"'\n]+)["']`)
	reTSImportOnly = regexp.MustCompile(`(?m)^\s*import\s+["']([^"'\n]+)["']`)
	reTSDynamicImp = regexp.MustCompile(`\bimport\s*\(\s*["']([^"'\n]+)["']\s*\)`)
	reTSRequire    = regexp.MustCompile(`\brequire\s*\(\s*["']([^"'\n]+)["']\s*\)`)

	reTSExportDecl      = regexp.MustCompile(`(?m)^\s*export\s+(?:default\s+)?(?:declare\s+)?(?:async\s+)?(?:abstract\s+)?(function|class|interface|type|enum|const\s+enum|const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
	reTSExportBraces    = regexp.MustCompile(`(?m)^\s*export\s+(?:type\s+)?\{([^}]+)\}`)
	reTSExportInterface = regexp.MustCompile(`(?m)^\s*export\s+(?:declare\s+)?interface\s+([A-Za-z_$][A-Za-z0-9_$]*)`)

	reTSHTTPCreateServer = regexp.MustCompile(`\b(https?)\.createServer\s*\(`)
	reTSCreateServerBare = regexp.MustCompile(`\bcreateServer\s*\(`)
	reTSExpressCall      = regexp.MustCompile(`\bexpress\s*\(`)
	reTSFastifyCall      = regexp.MustCompile(`\b[Ff]astify\s*\(`)
	reTSListenCall       = regexp.MustCompile(`\.listen\s*\(([^;]{0,160})\)`)
	reTSListenPortLit    = regexp.MustCompile(`(?:^|,|\{|port\s*:)\s*(\d{2,5})\b`)
	reTSWSServer         = regexp.MustCompile(`\bnew\s+(?:WebSocket\s*\.\s*Server|WebSocketServer)\s*\(([^;]{0,160})\)`)
	reTSGRPCServer       = regexp.MustCompile(`\bnew\s+(?:grpc\s*\.\s*)?Server\s*\(`)
	reTSGRPCBind         = regexp.MustCompile(`\.bindAsync\s*\(\s*["']([^"']+)["']`)
	reTSWorkerNew        = regexp.MustCompile(`\bnew\s+Worker\s*\(`)

	reTSFetchCall  = regexp.MustCompile(`\bfetch\s*\(\s*(?:"([^"\n]+)"|'([^'\n]+)'|` + "`" + `([^` + "`" + `\n$]+))`)
	reTSAxiosCall  = regexp.MustCompile(`\baxios\.(?:get|post|put|patch|delete|head|request)\s*\(\s*["']([^"'\n]+)["']`)
	reTSHTTPReq    = regexp.MustCompile(`\b(https?)\.(?:get|request)\s*\(\s*["']([^"'\n]+)["']`)
	reTSWSDialer   = regexp.MustCompile(`\bnew\s+WebSocket\s*\(\s*["'](wss?://[^"'\n]+)["']`)
	reTSGRPCClient = regexp.MustCompile(`\bnew\s+[A-Za-z_$][A-Za-z0-9_$]*Client\s*\(\s*["']([^"'\n]+)["']`)

	reTSEnvDot      = regexp.MustCompile(`\bprocess\.env\.([A-Za-z_][A-Za-z0-9_]*)`)
	reTSEnvBracket  = regexp.MustCompile(`\bprocess\.env\s*\[\s*["']([A-Za-z_][A-Za-z0-9_]*)["']\s*\]`)
	reTSEnvDestruct = regexp.MustCompile(`\{([^}]+)\}\s*=\s*process\.env\b`)

	reTSScriptTarget = regexp.MustCompile(`(?:^|\s)([A-Za-z0-9_./-]+\.(?:ts|tsx|mts|cts|js|mjs|cjs))\b`)
)

// Scan parses package.json, tsconfig.json, and .ts/.tsx/.mts/.cts files in sc.Files.
func (s *TSScanner) Scan(ctx context.Context, sc *ScanContext) error {
	if sc == nil || sc.Facts == nil {
		return nil
	}

	fileSet := make(map[string]FileEntry, len(sc.Files))
	var tsFiles []FileEntry
	var pkgJSONFiles []FileEntry
	var tsConfigFiles []FileEntry

	for _, f := range sc.Files {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if f.IsDir || facts.IsBlockedSecretFile(f.RelPath) {
			continue
		}
		if isInsideNodeModules(f.RelPath) {
			continue
		}
		fileSet[f.RelPath] = f

		switch {
		case f.Name == "package.json":
			pkgJSONFiles = append(pkgJSONFiles, f)
		case f.Name == "tsconfig.json" || (strings.HasPrefix(f.Name, "tsconfig.") && f.Ext == ".json"):
			tsConfigFiles = append(tsConfigFiles, f)
		case isTSFileExt(f.Ext):
			tsFiles = append(tsFiles, f)
		}
	}

	if len(pkgJSONFiles) == 0 && len(tsConfigFiles) == 0 && len(tsFiles) == 0 {
		return nil
	}

	tsConfigs := s.parseTSConfigs(sc, tsConfigFiles)
	manifests := s.parsePackageJSONs(sc, pkgJSONFiles, tsConfigs)

	if len(tsFiles) > 0 || len(tsConfigFiles) > 0 || len(manifests) > 0 {
		if !slices.Contains(sc.Facts.Languages, "typescript") {
			sc.Facts.Languages = append(sc.Facts.Languages, "typescript")
		}
	}

	// Emit ModuleFacts for package.json manifests (or standalone tsconfig.json if no package.json).
	for _, m := range manifests {
		sc.Facts.Modules = append(sc.Facts.Modules, facts.ModuleFact{
			Name:     m.name,
			Language: "typescript",
			Path:     m.relPath,
			Detail:   formatTSModuleDetail(m),
		})
	}
	if len(manifests) == 0 {
		for _, tc := range tsConfigs {
			if path.Base(tc.relPath) != "tsconfig.json" {
				continue
			}
			name := path.Base(tc.dir)
			if tc.dir == "." {
				name = sc.Facts.Repo
				if name == "" {
					name = "root"
				}
			}
			sc.Facts.Modules = append(sc.Facts.Modules, facts.ModuleFact{
				Name:     name,
				Language: "typescript",
				Path:     tc.relPath,
				Detail:   formatTSConfigDetail(tc),
			})
		}
	}

	// Index manifests by name and dir for workspace dependency & import resolution.
	manifestByName := make(map[string]*tsManifestInfo, len(manifests))
	for i := range manifests {
		m := &manifests[i]
		if m.name != "" {
			manifestByName[m.name] = m
		}
	}

	// Emit Entrypoints from package.json (main, module, bin, exports, scripts) and workspace dependencies.
	epSeen := make(map[string]bool)
	depSeen := make(map[string]bool)

	for i := range manifests {
		m := &manifests[i]
		mDemoted, _ := classifyTSPathDemotion(m.relPath, sc.DemotePath)
		s.extractManifestEntrypoints(m, mDemoted, fileSet, sc, epSeen)
		s.extractWorkspaceDeps(m, mDemoted, manifestByName, sc, depSeen)
	}

	// Group .ts/.tsx/.mts/.cts files by directory.
	pkgGroups := make(map[string]*tsPkgAcc)
	for _, f := range tsFiles {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		src, err := sc.ReadFile(f.RelPath)
		if err != nil {
			return err
		}
		clean, masked := preprocessTSSource(src)
		dir := path.Dir(f.RelPath)
		demoted, reason := classifyTSPathDemotion(f.RelPath, sc.DemotePath)

		acc, ok := pkgGroups[dir]
		if !ok {
			m := findNearestManifest(dir, manifests)
			pkgName, impPath := resolveTSPackageIdentity(dir, m)
			acc = &tsPkgAcc{
				dir:        dir,
				pkgName:    pkgName,
				importPath: impPath,
				exports:    make(map[string]bool),
			}
			pkgGroups[dir] = acc
		}

		if demoted {
			acc.hasTestFiles = true
		} else {
			acc.hasNonTestFiles = true
		}

		acc.files = append(acc.files, tsSourceFile{
			entry:     f,
			dir:       dir,
			isDemoted: demoted,
			reason:    reason,
			src:       src,
			clean:     clean,
			masked:    masked,
		})
	}

	dirs := make([]string, 0, len(pkgGroups))
	for d := range pkgGroups {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)

	secretByKey := make(map[string]*facts.SecretRef)

	for _, dir := range dirs {
		acc := pkgGroups[dir]
		pkgDemoted, pkgDemoteReason := classifyTSDirDemotion(acc, sc.DemotePath)

		for _, sf := range acc.files {
			fileDemoted := pkgDemoted || sf.isDemoted
			nearestManifest := findNearestManifest(sf.dir, manifests)
			nearestTSCfg := findNearestTSConfig(sf.dir, tsConfigs)

			// 1. Internal imports (relative, tsconfig paths alias, workspace package).
			imports := extractTSImportSpecifiers(sf.clean)
			for _, impSpec := range imports {
				targetImport, targetRel, resolved := resolveTSImport(
					impSpec,
					sf.dir,
					nearestManifest,
					nearestTSCfg,
					manifests,
					manifestByName,
					fileSet,
				)
				if !resolved || targetImport == "" || targetImport == acc.importPath {
					continue
				}
				targetDemoted := false
				if targetRel != "" {
					targetDemoted, _ = classifyTSPathDemotion(targetRel, sc.DemotePath)
				}
				edgeDemoted := fileDemoted || targetDemoted
				depKey := acc.importPath + "|" + targetImport + "|import|" + sf.entry.RelPath
				if !depSeen[depKey] {
					depSeen[depKey] = true
					sc.Facts.Dependencies = append(sc.Facts.Dependencies, facts.DependencyEdge{
						From:    acc.importPath,
						To:      targetImport,
						Kind:    "import",
						Path:    sf.entry.RelPath,
						Demoted: edgeDemoted,
					})
				}
			}

			// 2. Exports and interfaces.
			if !sf.isDemoted {
				for _, expName := range extractTSExports(sf.masked, sf.clean) {
					acc.exports[expName] = true
				}
				for _, iface := range extractTSInterfaces(sf.masked, sf.clean, acc.importPath, sf.entry.RelPath, fileDemoted) {
					sc.Facts.Interfaces = append(sc.Facts.Interfaces, iface)
				}
			}

			// 3. Listeners, services, workers, dialers.
			hasFileListener, hasFileWorker, hasFileCLI := inspectTSRuntimeCues(
				sf,
				acc,
				fileDemoted,
				sc.Facts,
			)
			if hasFileListener {
				acc.hasListener = true
			}
			if hasFileWorker {
				acc.hasWorker = true
			}
			if hasFileCLI {
				acc.hasCLI = true
			}

			if !fileDemoted && (hasFileListener || hasFileWorker || hasFileCLI) {
				epKey := sf.entry.RelPath
				if !epSeen[epKey] {
					epSeen[epKey] = true
					kind := "daemon"
					role := "service"
					if hasFileWorker && !hasFileListener {
						kind = "worker"
						role = "worker"
					} else if hasFileCLI && !hasFileListener && !hasFileWorker {
						kind = "cli"
						role = "cli"
					}
					sc.Facts.Entrypoints = append(sc.Facts.Entrypoints, facts.EntrypointFact{
						Name:     deriveTSEntrypointName(sf.entry.RelPath, nearestManifest),
						Kind:     kind,
						Path:     sf.entry.RelPath,
						Language: "typescript",
						Role:     role,
						Demoted:  false,
					})
				}
			}

			// 4. process.env metadata-only secret/env key extraction.
			if !fileDemoted {
				for _, envKey := range extractTSEnvKeys(sf.masked, sf.clean) {
					recordEnvSecret(secretByKey, envKey, sf.entry.RelPath, acc.importPath)
				}
			}
		}

		exports := make([]string, 0, len(acc.exports))
		for exp := range acc.exports {
			exports = append(exports, exp)
		}
		slices.Sort(exports)

		role := deriveTSPackageRole(acc, pkgDemoted, pkgDemoteReason)
		sc.Facts.Packages = append(sc.Facts.Packages, facts.PackageFact{
			Name:         acc.pkgName,
			ImportPath:   acc.importPath,
			Path:         acc.dir,
			Language:     "typescript",
			Role:         role,
			Demoted:      pkgDemoted,
			DemoteReason: pkgDemoteReason,
			Exports:      exports,
		})
	}

	for _, sec := range secretByKey {
		sc.Facts.Secrets = append(sc.Facts.Secrets, *sec)
	}

	return nil
}

func (s *TSScanner) parseTSConfigs(sc *ScanContext, files []FileEntry) []tsConfigInfo {
	configs := make([]tsConfigInfo, 0, len(files))
	for _, f := range files {
		data, err := sc.ReadFile(f.RelPath)
		if err != nil {
			continue
		}
		stripped := stripJSONC(data)
		var cfg tsConfigJSON
		if err := json.Unmarshal(stripped, &cfg); err != nil {
			continue
		}
		dir := path.Dir(f.RelPath)
		info := tsConfigInfo{
			dir:     dir,
			relPath: f.RelPath,
			rootDir: normalizeRelativeSubpath(dir, cfg.CompilerOptions.RootDir),
			outDir:  normalizeRelativeSubpath(dir, cfg.CompilerOptions.OutDir),
			baseURL: normalizeRelativeSubpath(dir, cfg.CompilerOptions.BaseURL),
			paths:   make(map[string][]string, len(cfg.CompilerOptions.Paths)),
		}
		baseDir := dir
		if info.baseURL != "" {
			baseDir = info.baseURL
		}
		for alias, targets := range cfg.CompilerOptions.Paths {
			var normTargets []string
			for _, t := range targets {
				nt := normalizeRelativeSubpath(baseDir, t)
				if nt != "" {
					normTargets = append(normTargets, nt)
				}
			}
			if len(normTargets) > 0 {
				info.paths[alias] = normTargets
			}
		}
		configs = append(configs, info)
	}

	// Longest directory prefix first, preferring tsconfig.json over tsconfig.*.json at same dir.
	slices.SortFunc(configs, func(a, b tsConfigInfo) int {
		if len(a.dir) != len(b.dir) {
			if len(a.dir) > len(b.dir) {
				return -1
			}
			return 1
		}
		if a.dir != b.dir {
			return strings.Compare(a.dir, b.dir)
		}
		if path.Base(a.relPath) == "tsconfig.json" && path.Base(b.relPath) != "tsconfig.json" {
			return -1
		}
		if path.Base(b.relPath) == "tsconfig.json" && path.Base(a.relPath) != "tsconfig.json" {
			return 1
		}
		return strings.Compare(a.relPath, b.relPath)
	})
	return configs
}

func (s *TSScanner) parsePackageJSONs(sc *ScanContext, files []FileEntry, tsConfigs []tsConfigInfo) []tsManifestInfo {
	manifests := make([]tsManifestInfo, 0, len(files))
	for _, f := range files {
		data, err := sc.ReadFile(f.RelPath)
		if err != nil {
			continue
		}
		var raw tsPackageJSON
		if err := json.Unmarshal(data, &raw); err != nil {
			continue
		}
		dir := path.Dir(f.RelPath)
		name := strings.TrimSpace(raw.Name)
		if name == "" {
			if dir == "." {
				name = sc.Facts.Repo
				if name == "" {
					name = "root"
				}
			} else {
				name = path.Base(dir)
			}
		}
		ws := parsePackageWorkspaces(raw.Workspaces)
		m := tsManifestInfo{
			dir:             dir,
			relPath:         f.RelPath,
			name:            name,
			version:         strings.TrimSpace(raw.Version),
			raw:             raw,
			workspaces:      ws,
			isWorkspaceRoot: len(ws) > 0,
		}
		if tc := findNearestTSConfig(dir, tsConfigs); tc != nil {
			m.rootDir = tc.rootDir
			m.outDir = tc.outDir
			m.baseURL = tc.baseURL
			m.paths = tc.paths
		}
		manifests = append(manifests, m)
	}

	// Mark workspace members.
	for i := range manifests {
		root := &manifests[i]
		if !root.isWorkspaceRoot {
			continue
		}
		for j := range manifests {
			if i == j {
				continue
			}
			member := &manifests[j]
			if isWorkspaceMember(root.dir, root.workspaces, member.dir) {
				member.isWorkspaceMem = true
			}
		}
	}

	// Longest directory prefix first for accurate nearest-manifest lookups.
	slices.SortFunc(manifests, func(a, b tsManifestInfo) int {
		if len(a.dir) != len(b.dir) {
			if len(a.dir) > len(b.dir) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.dir, b.dir)
	})
	return manifests
}

func (s *TSScanner) extractManifestEntrypoints(
	m *tsManifestInfo,
	mDemoted bool,
	fileSet map[string]FileEntry,
	sc *ScanContext,
	epSeen map[string]bool,
) {
	recordEP := func(name, kind, targetPath, role string) {
		if targetPath == "" {
			return
		}
		epDemoted := mDemoted
		if d, _ := classifyTSPathDemotion(targetPath, sc.DemotePath); d {
			epDemoted = true
		}
		key := targetPath + "|" + kind + "|" + name
		if epSeen[key] || epSeen[targetPath] {
			return
		}
		epSeen[key] = true
		epSeen[targetPath] = true
		sc.Facts.Entrypoints = append(sc.Facts.Entrypoints, facts.EntrypointFact{
			Name:     name,
			Kind:     kind,
			Path:     targetPath,
			Language: "typescript",
			Role:     role,
			Demoted:  epDemoted,
		})
	}

	if m.raw.Main != "" {
		if resolved := resolveManifestTargetPath(m, m.raw.Main, fileSet); resolved != "" {
			recordEP(m.name, "library", resolved, "package")
		}
	}
	if m.raw.Module != "" {
		if resolved := resolveManifestTargetPath(m, m.raw.Module, fileSet); resolved != "" {
			recordEP(m.name, "library", resolved, "package")
		}
	}

	for binName, binTarget := range parsePackageBin(m.raw.Bin, m.name) {
		resolved := resolveManifestTargetPath(m, binTarget, fileSet)
		if resolved == "" {
			resolved = m.relPath
		}
		recordEP(binName, "cli", resolved, "cli")
	}

	for _, expTarget := range parsePackageExports(m.raw.Exports) {
		if resolved := resolveManifestTargetPath(m, expTarget, fileSet); resolved != "" {
			recordEP(m.name, "library", resolved, "package")
		}
	}

	for scriptName, cmd := range m.raw.Scripts {
		lowerName := strings.ToLower(scriptName)
		if lowerName != "start" && lowerName != "serve" && lowerName != "dev" && lowerName != "worker" && !strings.HasPrefix(lowerName, "start:") {
			continue
		}
		matches := reTSScriptTarget.FindAllStringSubmatch(cmd, -1)
		for _, mm := range matches {
			if len(mm) < 2 {
				continue
			}
			resolved := resolveManifestTargetPath(m, mm[1], fileSet)
			if resolved == "" {
				continue
			}
			kind := "daemon"
			role := "service"
			if strings.Contains(lowerName, "worker") || strings.Contains(strings.ToLower(resolved), "worker") {
				kind = "worker"
				role = "worker"
			}
			recordEP(m.name+":"+scriptName, kind, resolved, role)
		}
	}
}

func (s *TSScanner) extractWorkspaceDeps(
	m *tsManifestInfo,
	mDemoted bool,
	manifestByName map[string]*tsManifestInfo,
	sc *ScanContext,
	depSeen map[string]bool,
) {
	allDeps := make([]map[string]string, 0, 4)
	allDeps = append(allDeps, m.raw.Dependencies, m.raw.PeerDeps, m.raw.OptionalDeps)
	// Include devDependencies only to mark test/internal workspace edges cleanly;
	// regular workspace dependencies use Kind: "workspace".
	for _, depMap := range allDeps {
		for depName := range depMap {
			target, ok := manifestByName[depName]
			if !ok || target.name == m.name {
				continue
			}
			targetDemoted, _ := classifyTSPathDemotion(target.relPath, sc.DemotePath)
			depKey := m.name + "|" + target.name + "|workspace|" + m.relPath
			if !depSeen[depKey] {
				depSeen[depKey] = true
				sc.Facts.Dependencies = append(sc.Facts.Dependencies, facts.DependencyEdge{
					From:    m.name,
					To:      target.name,
					Kind:    "workspace",
					Path:    m.relPath,
					Demoted: mDemoted || targetDemoted,
				})
			}
		}
	}
}

// stripJSONC removes // and /* */ comments and trailing commas from JSONC data
// while preserving string literals intact.
func stripJSONC(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	// Pass 1: strip line and block comments outside string literals.
	noComments := make([]byte, 0, len(data))
	inString := false
	escaped := false

	for i := 0; i < len(data); i++ {
		b := data[i]
		if inString {
			noComments = append(noComments, b)
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}

		if b == '"' {
			inString = true
			noComments = append(noComments, b)
			continue
		}
		if b == '/' && i+1 < len(data) {
			if data[i+1] == '/' {
				i += 2
				for i < len(data) && data[i] != '\n' {
					i++
				}
				if i < len(data) && data[i] == '\n' {
					noComments = append(noComments, '\n')
				}
				continue
			}
			if data[i+1] == '*' {
				i += 2
				for i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/') {
					if data[i] == '\n' {
						noComments = append(noComments, '\n')
					}
					i++
				}
				i++ // skip '/'
				continue
			}
		}
		noComments = append(noComments, b)
	}

	// Pass 2: remove trailing commas before '}' or ']' outside strings.
	out := make([]byte, 0, len(noComments))
	inString = false
	escaped = false
	for i := 0; i < len(noComments); i++ {
		b := noComments[i]
		if inString {
			out = append(out, b)
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}
		if b == '"' {
			inString = true
			out = append(out, b)
			continue
		}
		if b == ',' {
			j := i + 1
			for j < len(noComments) && isJSONWhitespace(noComments[j]) {
				j++
			}
			if j < len(noComments) && (noComments[j] == '}' || noComments[j] == ']') {
				continue
			}
		}
		out = append(out, b)
	}
	return out
}

func isJSONWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

// preprocessTSSource strips comments (producing clean) and additionally masks string/template
// literal contents with spaces (producing masked) so structural cues do not false-match strings.
func preprocessTSSource(src []byte) (clean string, masked string) {
	cleanBuf := make([]byte, 0, len(src))
	maskedBuf := make([]byte, 0, len(src))

	const (
		modeCode = iota
		modeSingle
		modeDouble
		modeTemplate
	)
	mode := modeCode
	escaped := false

	for i := 0; i < len(src); i++ {
		b := src[i]

		switch mode {
		case modeSingle, modeDouble:
			cleanBuf = append(cleanBuf, b)
			if escaped {
				escaped = false
				maskedBuf = append(maskedBuf, ' ')
				continue
			}
			if b == '\\' {
				escaped = true
				maskedBuf = append(maskedBuf, ' ')
				continue
			}
			if (mode == modeSingle && b == '\'') || (mode == modeDouble && b == '"') {
				mode = modeCode
				maskedBuf = append(maskedBuf, b)
				continue
			}
			if b == '\n' {
				maskedBuf = append(maskedBuf, '\n')
			} else {
				maskedBuf = append(maskedBuf, ' ')
			}

		case modeTemplate:
			cleanBuf = append(cleanBuf, b)
			if escaped {
				escaped = false
				maskedBuf = append(maskedBuf, ' ')
				continue
			}
			if b == '\\' {
				escaped = true
				maskedBuf = append(maskedBuf, ' ')
				continue
			}
			if b == '`' {
				mode = modeCode
				maskedBuf = append(maskedBuf, b)
				continue
			}
			if b == '\n' {
				maskedBuf = append(maskedBuf, '\n')
			} else {
				maskedBuf = append(maskedBuf, ' ')
			}

		case modeCode:
			if b == '/' && i+1 < len(src) {
				if src[i+1] == '/' {
					i += 2
					for i < len(src) && src[i] != '\n' {
						cleanBuf = append(cleanBuf, ' ')
						maskedBuf = append(maskedBuf, ' ')
						i++
					}
					if i < len(src) && src[i] == '\n' {
						cleanBuf = append(cleanBuf, '\n')
						maskedBuf = append(maskedBuf, '\n')
					}
					continue
				}
				if src[i+1] == '*' {
					i += 2
					for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
						if src[i] == '\n' {
							cleanBuf = append(cleanBuf, '\n')
							maskedBuf = append(maskedBuf, '\n')
						} else {
							cleanBuf = append(cleanBuf, ' ')
							maskedBuf = append(maskedBuf, ' ')
						}
						i++
					}
					i++ // skip '/'
					continue
				}
			}

			cleanBuf = append(cleanBuf, b)
			maskedBuf = append(maskedBuf, b)
			switch b {
			case '\'':
				mode = modeSingle
			case '"':
				mode = modeDouble
			case '`':
				mode = modeTemplate
			}
		}
	}

	return string(cleanBuf), string(maskedBuf)
}

func extractTSImportSpecifiers(clean string) []string {
	seen := make(map[string]bool)
	var specs []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			specs = append(specs, s)
		}
	}

	for _, m := range reTSImportFrom.FindAllStringSubmatch(clean, -1) {
		add(m[1])
	}
	for _, m := range reTSImportOnly.FindAllStringSubmatch(clean, -1) {
		add(m[1])
	}
	for _, m := range reTSDynamicImp.FindAllStringSubmatch(clean, -1) {
		add(m[1])
	}
	for _, m := range reTSRequire.FindAllStringSubmatch(clean, -1) {
		add(m[1])
	}
	return specs
}

func resolveTSImport(
	spec string,
	fromDir string,
	nearestManifest *tsManifestInfo,
	nearestTSCfg *tsConfigInfo,
	manifests []tsManifestInfo,
	manifestByName map[string]*tsManifestInfo,
	fileSet map[string]FileEntry,
) (targetImport string, targetFileRel string, ok bool) {
	// 1. Relative import (./ or ../).
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") || spec == "." || spec == ".." {
		joined := spec
		if fromDir != "." {
			joined = fromDir + "/" + spec
		}
		cleaned := path.Clean(strings.ReplaceAll(joined, "\\", "/"))
		norm, err := facts.NormalizeRelPath(cleaned)
		if err != nil {
			return "", "", false
		}
		resolved := matchTSFileCandidate(norm, fileSet)
		if resolved == "" {
			return "", "", false
		}
		targetDir := path.Dir(resolved)
		m := findNearestManifest(targetDir, manifests)
		_, imp := resolveTSPackageIdentity(targetDir, m)
		return imp, resolved, true
	}

	// 2. tsconfig.json paths alias.
	if nearestTSCfg != nil && len(nearestTSCfg.paths) > 0 {
		if resolved := matchTSConfigPaths(spec, nearestTSCfg.paths, fileSet); resolved != "" {
			targetDir := path.Dir(resolved)
			m := findNearestManifest(targetDir, manifests)
			_, imp := resolveTSPackageIdentity(targetDir, m)
			return imp, resolved, true
		}
	}

	// 3. Workspace package import (exact "@acme/pkg" or subpath "@acme/pkg/utils").
	if m, sub, matched := matchWorkspaceImport(spec, manifestByName); matched {
		if sub != "" {
			baseDir := m.dir
			if m.rootDir != "" {
				baseDir = m.rootDir
			}
			candidate := sub
			if baseDir != "." {
				candidate = baseDir + "/" + sub
			}
			if resolved := matchTSFileCandidate(candidate, fileSet); resolved != "" {
				targetDir := path.Dir(resolved)
				_, imp := resolveTSPackageIdentity(targetDir, m)
				return imp, resolved, true
			}
			if baseDir != m.dir {
				candidate = sub
				if m.dir != "." {
					candidate = m.dir + "/" + sub
				}
				if resolved := matchTSFileCandidate(candidate, fileSet); resolved != "" {
					targetDir := path.Dir(resolved)
					_, imp := resolveTSPackageIdentity(targetDir, m)
					return imp, resolved, true
				}
			}
		}
		return m.name, m.relPath, true
	}

	return "", "", false
}

func matchTSConfigPaths(spec string, paths map[string][]string, fileSet map[string]FileEntry) string {
	// Sort patterns by specificity (longer prefix first).
	patterns := make([]string, 0, len(paths))
	for pat := range paths {
		patterns = append(patterns, pat)
	}
	slices.SortFunc(patterns, func(a, b string) int {
		if len(a) != len(b) {
			if len(a) > len(b) {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})

	for _, pat := range patterns {
		targets := paths[pat]
		if starIdx := strings.IndexByte(pat, '*'); starIdx >= 0 {
			prefix := pat[:starIdx]
			suffix := pat[starIdx+1:]
			if !strings.HasPrefix(spec, prefix) || !strings.HasSuffix(spec, suffix) || len(spec) < len(prefix)+len(suffix) {
				continue
			}
			wildcard := spec[len(prefix) : len(spec)-len(suffix)]
			for _, t := range targets {
				replaced := strings.ReplaceAll(t, "*", wildcard)
				norm, err := facts.NormalizeRelPath(replaced)
				if err != nil {
					continue
				}
				if resolved := matchTSFileCandidate(norm, fileSet); resolved != "" {
					return resolved
				}
			}
		} else if spec == pat {
			for _, t := range targets {
				norm, err := facts.NormalizeRelPath(t)
				if err != nil {
					continue
				}
				if resolved := matchTSFileCandidate(norm, fileSet); resolved != "" {
					return resolved
				}
			}
		}
	}
	return ""
}

func matchWorkspaceImport(spec string, manifestByName map[string]*tsManifestInfo) (*tsManifestInfo, string, bool) {
	if m, ok := manifestByName[spec]; ok {
		return m, "", true
	}
	for name, m := range manifestByName {
		if strings.HasPrefix(spec, name+"/") {
			return m, strings.TrimPrefix(spec, name+"/"), true
		}
	}
	return nil, "", false
}

func matchTSFileCandidate(base string, fileSet map[string]FileEntry) string {
	norm, err := facts.NormalizeRelPath(base)
	if err != nil {
		return ""
	}
	if _, ok := fileSet[norm]; ok {
		return norm
	}

	// ESM TypeScript imports often use .js/.mjs/.cjs extensions referencing .ts/.mts/.cts sources.
	var candidates []string
	ext := strings.ToLower(path.Ext(norm))
	stem := strings.TrimSuffix(norm, path.Ext(norm))
	switch ext {
	case ".js", ".jsx":
		candidates = append(candidates, stem+".ts", stem+".tsx")
	case ".mjs":
		candidates = append(candidates, stem+".mts", stem+".ts")
	case ".cjs":
		candidates = append(candidates, stem+".cts", stem+".ts")
	default:
		candidates = append(candidates,
			norm+".ts", norm+".tsx", norm+".mts", norm+".cts",
			norm+"/index.ts", norm+"/index.tsx", norm+"/index.mts", norm+"/index.cts",
		)
	}

	for _, c := range candidates {
		if _, ok := fileSet[c]; ok {
			return c
		}
	}
	return ""
}

func extractTSExports(masked, clean string) []string {
	var out []string
	for _, m := range reTSExportDecl.FindAllStringSubmatch(masked, -1) {
		if len(m) >= 3 && m[2] != "" {
			out = append(out, m[2])
		}
	}
	for _, m := range reTSExportBraces.FindAllStringSubmatch(clean, -1) {
		if len(m) < 2 {
			continue
		}
		for _, item := range strings.Split(m[1], ",") {
			item = strings.TrimSpace(item)
			item = strings.TrimPrefix(item, "type ")
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if idx := strings.Index(item, " as "); idx >= 0 {
				alias := strings.TrimSpace(item[idx+4:])
				if alias != "" && alias != "default" {
					out = append(out, alias)
				}
				continue
			}
			out = append(out, item)
		}
	}
	return out
}

func extractTSInterfaces(masked, clean, pkgImport, relPath string, demoted bool) []facts.InterfaceFact {
	locs := reTSExportInterface.FindAllStringSubmatchIndex(masked, -1)
	if len(locs) == 0 {
		return nil
	}

	out := make([]facts.InterfaceFact, 0, len(locs))
	for _, loc := range locs {
		if len(loc) < 4 {
			continue
		}
		name := masked[loc[2]:loc[3]]
		bodyStart := strings.IndexByte(masked[loc[1]:], '{')
		if bodyStart < 0 {
			continue
		}
		openIdx := loc[1] + bodyStart
		closeIdx := findMatchingBrace(masked, openIdx)
		if closeIdx <= openIdx {
			continue
		}
		body := clean[openIdx+1 : closeIdx]
		methods := extractTSInterfaceMethods(body)
		out = append(out, facts.InterfaceFact{
			Name:    name,
			Package: pkgImport,
			Path:    relPath,
			Methods: methods,
			Demoted: demoted,
		})
	}
	return out
}

func extractTSInterfaceMethods(body string) []string {
	var methods []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		// Match method signature: foo(arg: T): R  OR  foo?: (arg: T) => R
		if parenIdx := strings.IndexByte(trimmed, '('); parenIdx > 0 {
			head := strings.TrimSpace(trimmed[:parenIdx])
			head = strings.TrimSuffix(head, "?")
			head = strings.TrimSuffix(head, ":")
			head = strings.TrimSpace(head)
			// Strip optional generic params like foo<T>(...)
			if ltIdx := strings.IndexByte(head, '<'); ltIdx > 0 {
				head = strings.TrimSpace(head[:ltIdx])
			}
			if isValidTSIdent(head) && !seen[head] {
				seen[head] = true
				methods = append(methods, head)
			}
		}
	}
	slices.Sort(methods)
	return methods
}

func inspectTSRuntimeCues(
	sf tsSourceFile,
	acc *tsPkgAcc,
	fileDemoted bool,
	rf *facts.RepoFacts,
) (hasListener, hasWorker, hasCLI bool) {
	masked := sf.masked
	clean := sf.clean
	relPath := sf.entry.RelPath
	component := acc.pkgName

	if strings.HasPrefix(string(sf.src), "#!") {
		hasCLI = true
	}

	// Track whether file already emitted an HTTP/WS/gRPC service so framework + listen combine cleanly.
	var httpPort string
	var wsPort string
	var grpcAddr string
	var hasHTTPFramework bool
	var hasHTTPS bool
	var hasWS bool
	var hasGRPC bool

	if m := reTSHTTPCreateServer.FindStringSubmatch(masked); len(m) >= 2 {
		hasHTTPFramework = true
		if m[1] == "https" {
			hasHTTPS = true
		}
	}
	if reTSCreateServerBare.MatchString(masked) && (strings.Contains(clean, `"http"`) || strings.Contains(clean, `'http'`) || strings.Contains(clean, `"https"`) || strings.Contains(clean, `'https'`)) {
		hasHTTPFramework = true
		if strings.Contains(clean, `"https"`) || strings.Contains(clean, `'https'`) {
			hasHTTPS = true
		}
	}
	if reTSExpressCall.MatchString(masked) || reTSFastifyCall.MatchString(masked) {
		hasHTTPFramework = true
	}

	for _, lm := range reTSListenCall.FindAllStringSubmatch(masked, -1) {
		hasHTTPFramework = true
		if len(lm) >= 2 {
			if pm := reTSListenPortLit.FindStringSubmatch(lm[1]); len(pm) >= 2 && httpPort == "" {
				httpPort = pm[1]
			}
		}
	}

	if wm := reTSWSServer.FindStringSubmatch(masked); len(wm) > 0 {
		hasWS = true
		if len(wm) >= 2 {
			if pm := reTSListenPortLit.FindStringSubmatch(wm[1]); len(pm) >= 2 {
				wsPort = pm[1]
			}
		}
	}

	if reTSGRPCServer.MatchString(masked) {
		hasGRPC = true
	}
	if bm := reTSGRPCBind.FindStringSubmatch(clean); len(bm) >= 2 {
		hasGRPC = true
		grpcAddr = bm[1]
	}

	if hasHTTPFramework {
		hasListener = true
		proto := "http"
		if hasHTTPS {
			proto = "https"
		}
		rf.Listeners = append(rf.Listeners, facts.EndpointFact{
			Protocol:  proto,
			Port:      httpPort,
			Path:      relPath,
			Component: component,
			Demoted:   fileDemoted,
		})
		rf.Services = append(rf.Services, facts.ServiceFact{
			Name:     component + "-http",
			Kind:     "http",
			Path:     relPath,
			Protocol: proto,
			Demoted:  fileDemoted,
		})
	}

	if hasWS {
		hasListener = true
		rf.Listeners = append(rf.Listeners, facts.EndpointFact{
			Protocol:  "ws",
			Port:      wsPort,
			Path:      relPath,
			Component: component,
			Demoted:   fileDemoted,
		})
		rf.Services = append(rf.Services, facts.ServiceFact{
			Name:     component + "-ws",
			Kind:     "websocket",
			Path:     relPath,
			Protocol: "ws",
			Demoted:  fileDemoted,
		})
	}

	if hasGRPC {
		hasListener = true
		rf.Listeners = append(rf.Listeners, facts.EndpointFact{
			Protocol:  "grpc",
			Address:   grpcAddr,
			Port:      extractEndpointPort(grpcAddr),
			Path:      relPath,
			Component: component,
			Demoted:   fileDemoted,
		})
		rf.Services = append(rf.Services, facts.ServiceFact{
			Name:     component + "-grpc",
			Kind:     "grpc",
			Path:     relPath,
			Protocol: "grpc",
			Demoted:  fileDemoted,
		})
	}

	if reTSWorkerNew.MatchString(masked) {
		hasWorker = true
		rf.Services = append(rf.Services, facts.ServiceFact{
			Name:     component + "-worker",
			Kind:     "worker",
			Path:     relPath,
			Protocol: "worker",
			Demoted:  fileDemoted,
		})
	}

	// Outbound dialers.
	for _, fm := range reTSFetchCall.FindAllStringSubmatch(clean, -1) {
		target := firstNonEmpty(fm[1], fm[2], fm[3])
		if target == "" {
			continue
		}
		rf.Dialers = append(rf.Dialers, facts.EndpointFact{
			Protocol:  schemeOrDefault(target, "http"),
			Address:   target,
			Port:      extractEndpointPort(target),
			Path:      relPath,
			Component: component,
			Demoted:   fileDemoted,
		})
	}

	for _, am := range reTSAxiosCall.FindAllStringSubmatch(clean, -1) {
		target := am[1]
		if target == "" {
			continue
		}
		rf.Dialers = append(rf.Dialers, facts.EndpointFact{
			Protocol:  schemeOrDefault(target, "http"),
			Address:   target,
			Port:      extractEndpointPort(target),
			Path:      relPath,
			Component: component,
			Demoted:   fileDemoted,
		})
	}

	for _, hm := range reTSHTTPReq.FindAllStringSubmatch(clean, -1) {
		if len(hm) < 3 || hm[2] == "" {
			continue
		}
		rf.Dialers = append(rf.Dialers, facts.EndpointFact{
			Protocol:  schemeOrDefault(hm[2], hm[1]),
			Address:   hm[2],
			Port:      extractEndpointPort(hm[2]),
			Path:      relPath,
			Component: component,
			Demoted:   fileDemoted,
		})
	}

	for _, wm := range reTSWSDialer.FindAllStringSubmatch(clean, -1) {
		target := wm[1]
		proto := "ws"
		if strings.HasPrefix(strings.ToLower(target), "wss://") {
			proto = "wss"
		}
		rf.Dialers = append(rf.Dialers, facts.EndpointFact{
			Protocol:  proto,
			Address:   target,
			Port:      extractEndpointPort(target),
			Path:      relPath,
			Component: component,
			Demoted:   fileDemoted,
		})
	}

	for _, gm := range reTSGRPCClient.FindAllStringSubmatch(clean, -1) {
		target := gm[1]
		if target == "" {
			continue
		}
		rf.Dialers = append(rf.Dialers, facts.EndpointFact{
			Protocol:  "grpc",
			Address:   target,
			Port:      extractEndpointPort(target),
			Path:      relPath,
			Component: component,
			Demoted:   fileDemoted,
		})
	}

	return hasListener, hasWorker, hasCLI
}

func extractTSEnvKeys(masked, clean string) []string {
	seen := make(map[string]bool)
	var keys []string
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k != "" && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}

	for _, m := range reTSEnvDot.FindAllStringSubmatch(masked, -1) {
		add(m[1])
	}
	for _, m := range reTSEnvBracket.FindAllStringSubmatch(clean, -1) {
		add(m[1])
	}
	for _, m := range reTSEnvDestruct.FindAllStringSubmatch(masked, -1) {
		for _, field := range strings.Split(m[1], ",") {
			field = strings.TrimSpace(field)
			if field == "" {
				continue
			}
			// Handle "KEY: localVar = 'default'" or "KEY = 'default'" or "KEY".
			if eqIdx := strings.IndexByte(field, '='); eqIdx >= 0 {
				field = strings.TrimSpace(field[:eqIdx])
			}
			if colIdx := strings.IndexByte(field, ':'); colIdx >= 0 {
				field = strings.TrimSpace(field[:colIdx])
			}
			if isValidTSIdent(field) {
				add(field)
			}
		}
	}
	return keys
}

func parsePackageWorkspaces(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		return cleanNonEmptyStrings(list)
	}
	var obj struct {
		Packages []string `json:"packages"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return cleanNonEmptyStrings(obj.Packages)
	}
	return nil
}

func parsePackageBin(raw json.RawMessage, defaultName string) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil && strings.TrimSpace(single) != "" {
		return map[string]string{defaultName: strings.TrimSpace(single)}
	}
	var multi map[string]string
	if err := json.Unmarshal(raw, &multi); err == nil && len(multi) > 0 {
		return multi
	}
	return nil
}

func parsePackageExports(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch tv := v.(type) {
		case string:
			if strings.TrimSpace(tv) != "" {
				out = append(out, strings.TrimSpace(tv))
			}
		case []any:
			for _, item := range tv {
				walk(item)
			}
		case map[string]any:
			keys := make([]string, 0, len(tv))
			for k := range tv {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				walk(tv[k])
			}
		}
	}
	walk(parsed)
	return out
}

func resolveManifestTargetPath(m *tsManifestInfo, rawTarget string, fileSet map[string]FileEntry) string {
	norm := normalizeRelativeSubpath(m.dir, rawTarget)
	if norm == "" {
		return ""
	}
	if resolved := matchTSFileCandidate(norm, fileSet); resolved != "" {
		return resolved
	}

	// Map outDir build artifact paths (e.g., dist/index.js) back to TS source paths (e.g., src/index.ts).
	if m.outDir != "" && (norm == m.outDir || strings.HasPrefix(norm, m.outDir+"/")) {
		sub := strings.TrimPrefix(norm, m.outDir+"/")
		srcBase := m.rootDir
		if srcBase == "" {
			if m.dir == "." {
				srcBase = "src"
			} else {
				srcBase = m.dir + "/src"
			}
		}
		candidate := srcBase + "/" + sub
		if resolved := matchTSFileCandidate(candidate, fileSet); resolved != "" {
			return resolved
		}
	}

	// Common fallback: dist/... or build/... -> src/...
	for _, buildPrefix := range []string{"dist/", "build/", "lib/"} {
		relToPkg := norm
		if m.dir != "." {
			if !strings.HasPrefix(norm, m.dir+"/") {
				continue
			}
			relToPkg = strings.TrimPrefix(norm, m.dir+"/")
		}
		if strings.HasPrefix(relToPkg, buildPrefix) {
			sub := strings.TrimPrefix(relToPkg, buildPrefix)
			candidate := "src/" + sub
			if m.dir != "." {
				candidate = m.dir + "/src/" + sub
			}
			if resolved := matchTSFileCandidate(candidate, fileSet); resolved != "" {
				return resolved
			}
		}
	}

	return ""
}

func normalizeRelativeSubpath(baseDir, raw string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if trimmed == "" || strings.HasPrefix(trimmed, "/") {
		return ""
	}
	if len(trimmed) >= 2 && trimmed[1] == ':' && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) {
		return ""
	}
	joined := trimmed
	if baseDir != "" && baseDir != "." {
		joined = baseDir + "/" + trimmed
	}
	cleaned := path.Clean(joined)
	norm, err := facts.NormalizeRelPath(cleaned)
	if err != nil {
		return ""
	}
	return norm
}

func isWorkspaceMember(rootDir string, patterns []string, memberDir string) bool {
	if memberDir == rootDir {
		return false
	}
	relMember := memberDir
	if rootDir != "." {
		if !strings.HasPrefix(memberDir, rootDir+"/") {
			return false
		}
		relMember = strings.TrimPrefix(memberDir, rootDir+"/")
	}
	for _, rawPat := range patterns {
		pat := strings.TrimSpace(rawPat)
		pat = strings.TrimPrefix(pat, "./")
		pat = strings.TrimSuffix(pat, "/")
		if pat == "" || strings.HasPrefix(pat, "!") {
			continue
		}
		if MatchGlob(pat, relMember) {
			return true
		}
	}
	return false
}

func findNearestManifest(dir string, manifests []tsManifestInfo) *tsManifestInfo {
	for i := range manifests {
		m := &manifests[i]
		if m.dir == "." || dir == m.dir || strings.HasPrefix(dir, m.dir+"/") {
			return m
		}
	}
	return nil
}

func findNearestTSConfig(dir string, configs []tsConfigInfo) *tsConfigInfo {
	for i := range configs {
		c := &configs[i]
		if c.dir == "." || dir == c.dir || strings.HasPrefix(dir, c.dir+"/") {
			return c
		}
	}
	return nil
}

func resolveTSPackageIdentity(dir string, m *tsManifestInfo) (pkgName, importPath string) {
	if m == nil {
		if dir == "." {
			return "root", "."
		}
		return path.Base(dir), dir
	}

	if dir == m.dir || (m.rootDir != "" && dir == m.rootDir) {
		return m.name, m.name
	}

	sub := dir
	if m.rootDir != "" && strings.HasPrefix(dir, m.rootDir+"/") {
		sub = strings.TrimPrefix(dir, m.rootDir+"/")
	} else if m.dir != "." && strings.HasPrefix(dir, m.dir+"/") {
		sub = strings.TrimPrefix(dir, m.dir+"/")
	}

	if sub == "." || sub == "" {
		return m.name, m.name
	}
	return path.Base(dir), m.name + "/" + sub
}

func classifyTSPathDemotion(relPath string, demoteFn func(string) bool) (bool, string) {
	norm, err := facts.NormalizeRelPath(relPath)
	if err != nil {
		return false, ""
	}
	lower := strings.ToLower(norm)
	base := path.Base(lower)

	for _, seg := range strings.Split(lower, "/") {
		switch seg {
		case "mocks", "mock", "__mocks__", "testdata", "fixtures":
			return true, "mock"
		case "test", "tests", "__tests__", "spec", "specs":
			return true, "test"
		}
	}

	if strings.Contains(base, ".mock.") {
		return true, "mock"
	}

	testSuffixes := []string{
		".test.ts", ".test.tsx", ".test.mts", ".test.cts",
		".spec.ts", ".spec.tsx", ".spec.mts", ".spec.cts",
	}
	for _, suf := range testSuffixes {
		if strings.HasSuffix(base, suf) {
			return true, "test"
		}
	}

	if demoteFn != nil && demoteFn(norm) {
		return true, "test"
	}
	return false, ""
}

func classifyTSDirDemotion(acc *tsPkgAcc, demoteFn func(string) bool) (bool, string) {
	if demoted, reason := classifyTSPathDemotion(acc.dir, demoteFn); demoted {
		return true, reason
	}
	if !acc.hasNonTestFiles && acc.hasTestFiles {
		for _, sf := range acc.files {
			if sf.reason == "mock" {
				return true, "mock"
			}
		}
		return true, "test"
	}
	return false, ""
}

func deriveTSPackageRole(acc *tsPkgAcc, demoted bool, demoteReason string) string {
	if demoted {
		return demoteReason
	}
	if acc.hasListener {
		return "service"
	}
	if acc.hasWorker {
		return "worker"
	}
	if acc.hasCLI {
		return "cli"
	}
	return ""
}

func deriveTSEntrypointName(relPath string, m *tsManifestInfo) string {
	stem := strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
	if m != nil && m.name != "" {
		if stem == "index" || stem == "main" || stem == "server" {
			return m.name
		}
		return m.name + "/" + stem
	}
	return stem
}

func formatTSModuleDetail(m tsManifestInfo) string {
	var parts []string
	if m.version != "" {
		parts = append(parts, "v"+m.version)
	}
	if m.isWorkspaceRoot {
		parts = append(parts, "workspaces="+strings.Join(m.workspaces, ","))
	} else if m.isWorkspaceMem {
		parts = append(parts, "workspace-member")
	}
	if m.rootDir != "" {
		parts = append(parts, "rootDir="+m.rootDir)
	}
	if m.outDir != "" {
		parts = append(parts, "outDir="+m.outDir)
	}
	return strings.Join(parts, "; ")
}

func formatTSConfigDetail(tc tsConfigInfo) string {
	var parts []string
	if tc.rootDir != "" {
		parts = append(parts, "rootDir="+tc.rootDir)
	}
	if tc.outDir != "" {
		parts = append(parts, "outDir="+tc.outDir)
	}
	return strings.Join(parts, "; ")
}

func isTSFileExt(ext string) bool {
	switch ext {
	case ".ts", ".tsx", ".mts", ".cts":
		return true
	default:
		return false
	}
}

func isInsideNodeModules(relPath string) bool {
	for _, seg := range strings.Split(strings.ToLower(relPath), "/") {
		if seg == "node_modules" {
			return true
		}
	}
	return false
}

func findMatchingBrace(s string, openIdx int) int {
	depth := 0
	for i := openIdx; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func isValidTSIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
		isNum := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isNum {
			return false
		}
	}
	return true
}

func cleanNonEmptyStrings(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if t := strings.TrimSpace(item); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
