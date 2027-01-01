package extract

import (
	"bufio"
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/amanmagar/drawctl/pkg/facts"
)

func init() {
	RegisterScanner(&GoScanner{})
}

// GoScanner extracts Go module, package, entrypoint, interface, concurrency,
// network listener/dialer, internal dependency, and env-var key facts using stdlib go/ast.
type GoScanner struct{}

// Name returns the scanner identifier.
func (s *GoScanner) Name() string {
	return "go"
}

type goModuleInfo struct {
	dir       string
	modPath   string
	goVersion string
	relPath   string
}

type goPkgGroupKey struct {
	dir     string
	pkgName string
}

type goParsedFile struct {
	entry     FileEntry
	dir       string
	isTest    bool
	astFile   *ast.File
	importMap map[string]string // local alias -> import path
}

type goPkgAcc struct {
	key             goPkgGroupKey
	importPath      string
	hasNonTestFiles bool
	hasTestFiles    bool
	hasListener     bool
	hasWorker       bool
	hasMain         bool
	mainIsDaemon    bool
	exports         map[string]bool
	files           []goParsedFile
}

// Scan parses go.mod and .go files in sc.Files using stdlib go/ast.
func (s *GoScanner) Scan(ctx context.Context, sc *ScanContext) error {
	if sc == nil || sc.Facts == nil {
		return nil
	}

	mods := s.parseGoMods(sc)
	for _, m := range mods {
		detail := ""
		if m.goVersion != "" {
			detail = "go " + m.goVersion
		}
		sc.Facts.Modules = append(sc.Facts.Modules, facts.ModuleFact{
			Name:     m.modPath,
			Language: "go",
			Path:     m.relPath,
			Detail:   detail,
		})
	}

	pkgGroups := make(map[goPkgGroupKey]*goPkgAcc)
	fset := token.NewFileSet()

	for _, f := range sc.Files {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if f.IsDir || f.Ext != ".go" {
			continue
		}
		if facts.IsBlockedSecretFile(f.RelPath) {
			continue
		}

		src, err := sc.ReadFile(f.RelPath)
		if err != nil {
			return err
		}

		astFile, parseErr := parser.ParseFile(fset, f.RelPath, src, parser.ParseComments)
		if parseErr != nil && astFile == nil {
			// Skip unparseable Go snippet files gracefully without aborting extraction.
			continue
		}
		if astFile == nil || astFile.Name == nil {
			continue
		}

		dir := path.Dir(f.RelPath)
		pkgName := astFile.Name.Name
		key := goPkgGroupKey{dir: dir, pkgName: pkgName}

		acc, ok := pkgGroups[key]
		if !ok {
			acc = &goPkgAcc{
				key:        key,
				importPath: resolveGoImportPath(dir, pkgName, mods),
				exports:    make(map[string]bool),
			}
			pkgGroups[key] = acc
		}

		isTest := strings.HasSuffix(f.RelPath, "_test.go") || strings.HasSuffix(pkgName, "_test")
		if isTest {
			acc.hasTestFiles = true
		} else {
			acc.hasNonTestFiles = true
		}

		impMap := buildImportAliasMap(astFile)
		acc.files = append(acc.files, goParsedFile{
			entry:     f,
			dir:       dir,
			isTest:    isTest,
			astFile:   astFile,
			importMap: impMap,
		})
	}

	// Sort package group keys deterministically.
	groupKeys := make([]goPkgGroupKey, 0, len(pkgGroups))
	for k := range pkgGroups {
		groupKeys = append(groupKeys, k)
	}
	slices.SortFunc(groupKeys, func(a, b goPkgGroupKey) int {
		if c := strings.Compare(a.dir, b.dir); c != 0 {
			return c
		}
		return strings.Compare(a.pkgName, b.pkgName)
	})

	depSeen := make(map[string]bool)
	secretByKey := make(map[string]*facts.SecretRef)
	workerSeen := make(map[string]bool)
	serviceSeen := make(map[string]bool)

	for _, gk := range groupKeys {
		acc := pkgGroups[gk]
		pkgDemoted, demoteReason := classifyPackageDemotion(acc, sc.DemotePath)

		for _, pf := range acc.files {
			fileDemoted := pkgDemoted || pf.isTest || sc.DemotePath(pf.entry.RelPath)

			// Internal package dependency edges.
			for _, impSpec := range pf.astFile.Imports {
				impPath, err := strconv.Unquote(impSpec.Path.Value)
				if err != nil || impPath == "" {
					continue
				}
				if mod, subRel, ok := matchModuleImport(impPath, mods); ok {
					targetDemoted := isDemotedImport(mod, subRel, sc.DemotePath)
					edgeDemoted := fileDemoted || targetDemoted
					depKey := acc.importPath + "|" + impPath + "|" + pf.entry.RelPath + "|" + strconv.FormatBool(edgeDemoted)
					if !depSeen[depKey] {
						depSeen[depKey] = true
						sc.Facts.Dependencies = append(sc.Facts.Dependencies, facts.DependencyEdge{
							From:    acc.importPath,
							To:      impPath,
							Kind:    "import",
							Path:    pf.entry.RelPath,
							Demoted: edgeDemoted,
						})
					}
				}
			}

			// Declarations: types, interfaces, functions, main entrypoints, goroutines, endpoints, env keys.
			for _, decl := range pf.astFile.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch sp := spec.(type) {
						case *ast.TypeSpec:
							if !pf.isTest && ast.IsExported(sp.Name.Name) {
								acc.exports[sp.Name.Name] = true
							}
							if iface, ok := sp.Type.(*ast.InterfaceType); ok && ast.IsExported(sp.Name.Name) {
								methods := extractInterfaceMethods(iface)
								sc.Facts.Interfaces = append(sc.Facts.Interfaces, facts.InterfaceFact{
									Name:    sp.Name.Name,
									Package: acc.importPath,
									Path:    pf.entry.RelPath,
									Methods: methods,
									Demoted: fileDemoted,
								})
							}
						case *ast.ValueSpec:
							if !pf.isTest {
								for _, name := range sp.Names {
									if ast.IsExported(name.Name) {
										acc.exports[name.Name] = true
									}
								}
							}
						}
					}

				case *ast.FuncDecl:
					if !pf.isTest && d.Recv == nil && ast.IsExported(d.Name.Name) {
						acc.exports[d.Name.Name] = true
					}
					isMainFunc := gk.pkgName == "main" && d.Recv == nil && d.Name.Name == "main" && !pf.isTest
					if isMainFunc {
						acc.hasMain = true
					}
					if d.Body != nil {
						fnInfo := inspectGoFuncBody(
							d.Body,
							pf,
							acc,
							fileDemoted,
							sc.Facts,
							secretByKey,
						)
						if fnInfo.hasListener {
							acc.hasListener = true
						}
						if fnInfo.hasWorker {
							acc.hasWorker = true
							wKey := acc.key.dir + "|" + d.Name.Name + "|" + pf.entry.RelPath
							if !workerSeen[wKey] {
								workerSeen[wKey] = true
								sc.Facts.Services = append(sc.Facts.Services, facts.ServiceFact{
									Name:     gk.pkgName + "." + d.Name.Name,
									Kind:     "worker",
									Path:     pf.entry.RelPath,
									Protocol: "goroutine",
									Demoted:  fileDemoted,
								})
							}
						}
						for _, srv := range fnInfo.services {
							sKey := acc.key.dir + "|" + srv.Kind + "|" + srv.Protocol + "|" + pf.entry.RelPath
							if !serviceSeen[sKey] {
								serviceSeen[sKey] = true
								sc.Facts.Services = append(sc.Facts.Services, srv)
							}
						}
						if isMainFunc && (fnInfo.hasListener || fnInfo.hasWorker) {
							acc.mainIsDaemon = true
						}
					}
					if isMainFunc {
						epKind := "cli"
						epRole := "cli"
						if acc.mainIsDaemon || acc.hasListener || acc.hasWorker {
							epKind = "daemon"
							epRole = "service"
						}
						sc.Facts.Entrypoints = append(sc.Facts.Entrypoints, facts.EntrypointFact{
							Name:     deriveMainEntrypointName(gk.dir, mods),
							Kind:     epKind,
							Path:     pf.entry.RelPath,
							Language: "go",
							Role:     epRole,
							Demoted:  fileDemoted,
						})
					}
				}
			}
		}

		// Record PackageFact.
		exports := make([]string, 0, len(acc.exports))
		for exp := range acc.exports {
			exports = append(exports, exp)
		}
		slices.Sort(exports)

		pkgRole := derivePackageRole(acc, pkgDemoted, demoteReason)
		sc.Facts.Packages = append(sc.Facts.Packages, facts.PackageFact{
			Name:         gk.pkgName,
			ImportPath:   acc.importPath,
			Path:         gk.dir,
			Language:     "go",
			Role:         pkgRole,
			Demoted:      pkgDemoted,
			DemoteReason: demoteReason,
			Exports:      exports,
		})
	}

	for _, sec := range secretByKey {
		sc.Facts.Secrets = append(sc.Facts.Secrets, *sec)
	}
	return nil
}

func (s *GoScanner) parseGoMods(sc *ScanContext) []goModuleInfo {
	var mods []goModuleInfo
	for _, f := range sc.Files {
		if f.IsDir || f.Name != "go.mod" {
			continue
		}
		data, err := sc.ReadFile(f.RelPath)
		if err != nil {
			continue
		}
		modPath, goVer := parseGoModBytes(data)
		if modPath == "" {
			continue
		}
		mods = append(mods, goModuleInfo{
			dir:       path.Dir(f.RelPath),
			modPath:   modPath,
			goVersion: goVer,
			relPath:   f.RelPath,
		})
	}
	// Longest directory prefix first for accurate nested module matching.
	slices.SortFunc(mods, func(a, b goModuleInfo) int {
		if len(a.dir) != len(b.dir) {
			if len(a.dir) > len(b.dir) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.dir, b.dir)
	})
	return mods
}

func parseGoModBytes(data []byte) (modPath, goVersion string) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "module":
			if modPath == "" {
				raw := fields[1]
				if unq, err := strconv.Unquote(raw); err == nil {
					modPath = unq
				} else {
					modPath = raw
				}
			}
		case "go":
			if goVersion == "" {
				goVersion = fields[1]
			}
		}
	}
	return modPath, goVersion
}

func resolveGoImportPath(dir, pkgName string, mods []goModuleInfo) string {
	for _, m := range mods {
		if m.dir == "." {
			if dir == "." {
				return m.modPath
			}
			return m.modPath + "/" + dir
		}
		if dir == m.dir {
			return m.modPath
		}
		if strings.HasPrefix(dir, m.dir+"/") {
			sub := strings.TrimPrefix(dir, m.dir+"/")
			return m.modPath + "/" + sub
		}
	}
	if dir == "." {
		return pkgName
	}
	return dir
}

func matchModuleImport(impPath string, mods []goModuleInfo) (goModuleInfo, string, bool) {
	for _, m := range mods {
		if impPath == m.modPath {
			return m, m.dir, true
		}
		if strings.HasPrefix(impPath, m.modPath+"/") {
			sub := strings.TrimPrefix(impPath, m.modPath+"/")
			if m.dir != "." {
				sub = m.dir + "/" + sub
			}
			return m, sub, true
		}
	}
	return goModuleInfo{}, "", false
}

func isDemotedImport(mod goModuleInfo, subRel string, demotePath func(string) bool) bool {
	if demotePath != nil && demotePath(subRel) {
		return true
	}
	lower := strings.ToLower(subRel)
	for _, seg := range strings.Split(lower, "/") {
		if seg == "mocks" || seg == "mock" || seg == "__mocks__" || seg == "testdata" || seg == "fixtures" {
			return true
		}
	}
	return false
}

func classifyPackageDemotion(acc *goPkgAcc, demotePath func(string) bool) (bool, string) {
	lowerDir := strings.ToLower(acc.key.dir)
	lowerPkg := strings.ToLower(acc.key.pkgName)

	for _, seg := range strings.Split(lowerDir, "/") {
		switch seg {
		case "mocks", "mock", "__mocks__", "testdata", "fixtures":
			return true, "mock"
		}
	}
	if lowerPkg == "mocks" || lowerPkg == "mock" {
		return true, "mock"
	}
	if strings.HasSuffix(lowerPkg, "_test") {
		return true, "test"
	}
	if demotePath != nil && demotePath(acc.key.dir) {
		return true, "test"
	}
	if !acc.hasNonTestFiles && acc.hasTestFiles {
		return true, "test"
	}
	return false, ""
}

func buildImportAliasMap(f *ast.File) map[string]string {
	m := make(map[string]string, len(f.Imports))
	for _, spec := range f.Imports {
		impPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || impPath == "" {
			continue
		}
		var alias string
		if spec.Name != nil {
			alias = spec.Name.Name
		} else {
			alias = defaultImportAlias(impPath)
		}
		if alias == "_" || alias == "." || alias == "" {
			continue
		}
		m[alias] = impPath
	}
	return m
}

func defaultImportAlias(impPath string) string {
	base := path.Base(impPath)
	if strings.HasPrefix(base, "v") && len(base) > 1 && isDigits(base[1:]) {
		parent := path.Dir(impPath)
		if parent != "." {
			base = path.Base(parent)
		}
	}
	if base == "quic-go" {
		return "quic"
	}
	if idx := strings.IndexByte(base, '-'); idx > 0 {
		// Common Go convention fallback if package omits hyphen suffix; also handle full base.
		return base
	}
	return base
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func extractInterfaceMethods(iface *ast.InterfaceType) []string {
	if iface == nil || iface.Methods == nil {
		return nil
	}
	methods := make([]string, 0, len(iface.Methods.List))
	for _, field := range iface.Methods.List {
		for _, name := range field.Names {
			if ast.IsExported(name.Name) {
				methods = append(methods, name.Name)
			}
		}
	}
	slices.Sort(methods)
	return methods
}

type funcBodyResult struct {
	hasListener bool
	hasWorker   bool
	services    []facts.ServiceFact
}

func inspectGoFuncBody(
	body *ast.BlockStmt,
	pf goParsedFile,
	acc *goPkgAcc,
	fileDemoted bool,
	rf *facts.RepoFacts,
	secretByKey map[string]*facts.SecretRef,
) funcBodyResult {
	var res funcBodyResult

	ast.Inspect(body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.GoStmt:
			res.hasWorker = true

		case *ast.CompositeLit:
			if sel, ok := node.Type.(*ast.SelectorExpr); ok {
				if pkgIdent, ok := sel.X.(*ast.Ident); ok && pf.importMap[pkgIdent.Name] == "net/http" && sel.Sel.Name == "Server" {
					addr := extractStructStringField(node, "Addr")
					if addr != "" {
						res.hasListener = true
						rf.Listeners = append(rf.Listeners, facts.EndpointFact{
							Protocol:  "http",
							Address:   addr,
							Port:      extractEndpointPort(addr),
							Path:      pf.entry.RelPath,
							Component: acc.key.pkgName,
							Demoted:   fileDemoted,
						})
						res.services = append(res.services, facts.ServiceFact{
							Name:     acc.key.pkgName + "-http",
							Kind:     "http",
							Path:     pf.entry.RelPath,
							Protocol: "http",
							Demoted:  fileDemoted,
						})
					}
				}
			}

		case *ast.CallExpr:
			sel, ok := node.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			method := sel.Sel.Name
			var pkgPath string
			var recvName string
			if id, ok := sel.X.(*ast.Ident); ok {
				recvName = id.Name
				pkgPath = pf.importMap[id.Name]
			}

			// 1. Metadata-only os.Getenv / os.LookupEnv extraction (key name only, never values).
			if pkgPath == "os" && (method == "Getenv" || method == "LookupEnv") && len(node.Args) >= 1 {
				if keyName, ok := extractStringLit(node.Args[0]); ok && keyName != "" && !fileDemoted {
					recordEnvSecret(secretByKey, keyName, pf.entry.RelPath, acc.importPath)
				}
				return true
			}

			// 2. Listeners (HTTP, TCP/TLS, QUIC, gRPC).
			if ep, srv, ok := matchGoListenerCall(pkgPath, recvName, method, node.Args, pf.entry.RelPath, acc.key.pkgName, fileDemoted); ok {
				res.hasListener = true
				rf.Listeners = append(rf.Listeners, ep)
				if srv != nil {
					res.services = append(res.services, *srv)
				}
				return true
			}

			// 3. Outbound Dialers (HTTP, TCP/TLS, QUIC, gRPC).
			if ep, ok := matchGoDialerCall(pkgPath, recvName, method, node.Args, pf.entry.RelPath, acc.key.pkgName, fileDemoted); ok {
				rf.Dialers = append(rf.Dialers, ep)
				return true
			}
		}
		return true
	})

	return res
}

func recordEnvSecret(secretByKey map[string]*facts.SecretRef, keyName, relPath, consumer string) {
	id := "env|" + keyName
	existing, ok := secretByKey[id]
	if !ok {
		secretByKey[id] = &facts.SecretRef{
			Name:       keyName,
			Kind:       "env",
			Sensitive:  isSensitiveEnvKey(keyName),
			Keys:       []string{keyName},
			SourcePath: relPath,
			Consumers:  []string{consumer},
		}
		return
	}
	if relPath < existing.SourcePath {
		existing.SourcePath = relPath
	}
	existing.Consumers = append(existing.Consumers, consumer)
}

func isSensitiveEnvKey(name string) bool {
	upper := strings.ToUpper(name)
	tokens := []string{"SECRET", "TOKEN", "KEY", "PASS", "PWD", "CRED", "AUTH", "PRIVATE", "CERT", "JWT", "SIGN", "DSN"}
	for _, tok := range tokens {
		if strings.Contains(upper, tok) {
			return true
		}
	}
	return false
}

func matchGoListenerCall(
	pkgPath, recvName, method string,
	args []ast.Expr,
	relPath, component string,
	demoted bool,
) (facts.EndpointFact, *facts.ServiceFact, bool) {
	switch {
	case pkgPath == "net/http" && (method == "ListenAndServe" || method == "ListenAndServeTLS"):
		proto := "http"
		if method == "ListenAndServeTLS" {
			proto = "https"
		}
		addr := firstStringArg(args, 0)
		return facts.EndpointFact{
				Protocol:  proto,
				Address:   addr,
				Port:      extractEndpointPort(addr),
				Path:      relPath,
				Component: component,
				Demoted:   demoted,
			}, &facts.ServiceFact{
				Name:     component + "-http",
				Kind:     "http",
				Path:     relPath,
				Protocol: proto,
				Demoted:  demoted,
			}, true

	case pkgPath == "" && (method == "ListenAndServe" || method == "ListenAndServeTLS"):
		proto := "http"
		if method == "ListenAndServeTLS" {
			proto = "https"
		}
		return facts.EndpointFact{
				Protocol:  proto,
				Path:      relPath,
				Component: component,
				Demoted:   demoted,
			}, &facts.ServiceFact{
				Name:     component + "-http",
				Kind:     "http",
				Path:     relPath,
				Protocol: proto,
				Demoted:  demoted,
			}, true

	case (pkgPath == "net" || pkgPath == "crypto/tls") && (method == "Listen" || method == "ListenPacket"):
		proto := "tcp"
		if pkgPath == "crypto/tls" {
			proto = "tls"
		} else if lit := firstStringArg(args, 0); lit != "" {
			proto = lit
		}
		addr := firstStringArg(args, 1)
		return facts.EndpointFact{
			Protocol:  proto,
			Address:   addr,
			Port:      extractEndpointPort(addr),
			Path:      relPath,
			Component: component,
			Demoted:   demoted,
		}, nil, true

	case (strings.Contains(pkgPath, "quic-go") || recvName == "quic") &&
		(method == "Listen" || method == "ListenAddr" || method == "ListenEarly" || method == "ListenAddrEarly"):
		var addr string
		if strings.Contains(method, "Addr") {
			addr = firstStringArg(args, 0)
		}
		return facts.EndpointFact{
				Protocol:  "quic",
				Address:   addr,
				Port:      extractEndpointPort(addr),
				Path:      relPath,
				Component: component,
				Demoted:   demoted,
			}, &facts.ServiceFact{
				Name:     component + "-quic",
				Kind:     "quic",
				Path:     relPath,
				Protocol: "quic",
				Demoted:  demoted,
			}, true

	case strings.HasSuffix(pkgPath, "google.golang.org/grpc") && method == "NewServer":
		return facts.EndpointFact{
				Protocol:  "grpc",
				Path:      relPath,
				Component: component,
				Demoted:   demoted,
			}, &facts.ServiceFact{
				Name:     component + "-grpc",
				Kind:     "grpc",
				Path:     relPath,
				Protocol: "grpc",
				Demoted:  demoted,
			}, true
	}

	return facts.EndpointFact{}, nil, false
}

func matchGoDialerCall(
	pkgPath, recvName, method string,
	args []ast.Expr,
	relPath, component string,
	demoted bool,
) (facts.EndpointFact, bool) {
	switch {
	case pkgPath == "net/http" && (method == "Get" || method == "Post" || method == "Head"):
		target := firstStringArg(args, 0)
		return facts.EndpointFact{
			Protocol:  schemeOrDefault(target, "http"),
			Address:   target,
			Port:      extractEndpointPort(target),
			Path:      relPath,
			Component: component,
			Demoted:   demoted,
		}, true

	case pkgPath == "net/http" && (method == "NewRequest" || method == "NewRequestWithContext"):
		urlIdx := 1
		if method == "NewRequestWithContext" {
			urlIdx = 2
		}
		target := firstStringArg(args, urlIdx)
		return facts.EndpointFact{
			Protocol:  schemeOrDefault(target, "http"),
			Address:   target,
			Port:      extractEndpointPort(target),
			Path:      relPath,
			Component: component,
			Demoted:   demoted,
		}, true

	case (pkgPath == "net" || pkgPath == "crypto/tls") && (method == "Dial" || method == "DialTimeout"):
		proto := "tcp"
		if pkgPath == "crypto/tls" {
			proto = "tls"
		} else if lit := firstStringArg(args, 0); lit != "" {
			proto = lit
		}
		addr := firstStringArg(args, 1)
		return facts.EndpointFact{
			Protocol:  proto,
			Address:   addr,
			Port:      extractEndpointPort(addr),
			Path:      relPath,
			Component: component,
			Demoted:   demoted,
		}, true

	case pkgPath == "" && (method == "Dial" || method == "DialContext") && len(args) >= 2:
		var network, addr string
		if method == "DialContext" && len(args) >= 3 {
			network = firstStringArg(args, 1)
			addr = firstStringArg(args, 2)
		} else if method == "Dial" {
			network = firstStringArg(args, 0)
			addr = firstStringArg(args, 1)
		}
		if network == "" {
			network = "tcp"
		}
		if addr != "" || strings.EqualFold(recvName, "dialer") {
			return facts.EndpointFact{
				Protocol:  network,
				Address:   addr,
				Port:      extractEndpointPort(addr),
				Path:      relPath,
				Component: component,
				Demoted:   demoted,
			}, true
		}

	case (strings.Contains(pkgPath, "quic-go") || recvName == "quic") &&
		(method == "Dial" || method == "DialAddr" || method == "DialEarly" || method == "DialAddrEarly"):
		var addr string
		if strings.Contains(method, "Addr") {
			addr = firstStringArg(args, 1)
		}
		return facts.EndpointFact{
			Protocol:  "quic",
			Address:   addr,
			Port:      extractEndpointPort(addr),
			Path:      relPath,
			Component: component,
			Demoted:   demoted,
		}, true

	case strings.HasSuffix(pkgPath, "google.golang.org/grpc") &&
		(method == "Dial" || method == "DialContext" || method == "NewClient"):
		addrIdx := 0
		if method == "DialContext" {
			addrIdx = 1
		}
		addr := firstStringArg(args, addrIdx)
		return facts.EndpointFact{
			Protocol:  "grpc",
			Address:   addr,
			Port:      extractEndpointPort(addr),
			Path:      relPath,
			Component: component,
			Demoted:   demoted,
		}, true
	}

	return facts.EndpointFact{}, false
}

func firstStringArg(args []ast.Expr, idx int) string {
	if idx < 0 || idx >= len(args) {
		return ""
	}
	s, _ := extractStringLit(args[idx])
	return s
}

func extractStringLit(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	val, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return val, true
}

func extractStructStringField(cl *ast.CompositeLit, fieldName string) string {
	for _, elt := range cl.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		id, ok := kv.Key.(*ast.Ident)
		if !ok || id.Name != fieldName {
			continue
		}
		if s, ok := extractStringLit(kv.Value); ok {
			return s
		}
	}
	return ""
}

func extractEndpointPort(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "://") {
		if u, err := url.Parse(trimmed); err == nil {
			if p := u.Port(); p != "" {
				return p
			}
			if u.Host != "" {
				if _, p, err := net.SplitHostPort(u.Host); err == nil {
					return p
				}
			}
		}
	}
	if _, p, err := net.SplitHostPort(trimmed); err == nil && isDigits(p) {
		return p
	}
	if strings.HasPrefix(trimmed, ":") && isDigits(trimmed[1:]) {
		return trimmed[1:]
	}
	return ""
}

func schemeOrDefault(target, fallback string) string {
	if strings.HasPrefix(strings.ToLower(target), "https://") {
		return "https"
	}
	if strings.HasPrefix(strings.ToLower(target), "http://") {
		return "http"
	}
	return fallback
}

func deriveMainEntrypointName(dir string, mods []goModuleInfo) string {
	if dir != "." && dir != "" {
		return path.Base(dir)
	}
	for _, m := range mods {
		if m.dir == "." && m.modPath != "" {
			return path.Base(m.modPath)
		}
	}
	return "main"
}

func derivePackageRole(acc *goPkgAcc, demoted bool, demoteReason string) string {
	if demoted {
		return demoteReason
	}
	if acc.hasMain {
		if acc.mainIsDaemon || acc.hasListener || acc.hasWorker {
			return "service"
		}
		return "cli"
	}
	if acc.hasListener {
		return "service"
	}
	if acc.hasWorker {
		return "worker"
	}
	return ""
}
