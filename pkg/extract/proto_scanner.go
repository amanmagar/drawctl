package extract

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/amanmagar/drawctl/pkg/facts"
)

func init() {
	RegisterScanner(&ProtoScanner{})
}

// ProtoScanner extracts Protobuf module, package, gRPC service, streaming RPC,
// message, and import dependency facts from .proto files using a pure-Go parser.
type ProtoScanner struct{}

// Name returns the scanner identifier.
func (s *ProtoScanner) Name() string {
	return "protobuf"
}

type protoTokenKind int

const (
	protoTokEOF protoTokenKind = iota
	protoTokIdent
	protoTokString
	protoTokPunct
)

type protoToken struct {
	kind protoTokenKind
	val  string
}

type protoRPCSpec struct {
	name            string
	clientStreaming bool
	serverStreaming bool
	requestType     string
	responseType    string
}

type protoServiceSpec struct {
	name string
	rpcs []protoRPCSpec
}

type protoFileAST struct {
	relPath    string
	dir        string
	syntax     string
	pkg        string
	goPackage  string
	imports    []string
	services   []protoServiceSpec
	messages   []string
	demoted    bool
	demoteKind string
}

type protoPkgAcc struct {
	dir             string
	pkgName         string
	hasNonDemoted   bool
	hasDemoted      bool
	hasServices     bool
	demoteKind      string
	exports         map[string]bool
	referencedTypes map[string]bool
	files           []protoFileAST
}

// Scan parses buf.yaml and .proto files in sc.Files using a pure-Go lexer/parser.
func (s *ProtoScanner) Scan(ctx context.Context, sc *ScanContext) error {
	if sc == nil || sc.Facts == nil {
		return nil
	}

	var protoFiles []FileEntry
	var bufManifests []FileEntry

	for _, f := range sc.Files {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if f.IsDir || facts.IsBlockedSecretFile(f.RelPath) {
			continue
		}
		switch {
		case f.Ext == ".proto":
			protoFiles = append(protoFiles, f)
		case f.Name == "buf.yaml" || f.Name == "buf.yml":
			bufManifests = append(bufManifests, f)
		}
	}

	if len(protoFiles) == 0 && len(bufManifests) == 0 {
		return nil
	}

	if !slices.Contains(sc.Facts.Languages, "protobuf") {
		sc.Facts.Languages = append(sc.Facts.Languages, "protobuf")
	}

	for _, bf := range bufManifests {
		data, err := sc.ReadFile(bf.RelPath)
		if err != nil {
			return err
		}
		mod := parseBufYAML(bf.RelPath, data, sc.Facts.Repo)
		sc.Facts.Modules = append(sc.Facts.Modules, mod)
	}

	parsedFiles := make([]protoFileAST, 0, len(protoFiles))
	fileByRel := make(map[string]*protoFileAST, len(protoFiles))

	for _, f := range protoFiles {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		src, err := sc.ReadFile(f.RelPath)
		if err != nil {
			return err
		}

		ast := parseProtoBytes(f.RelPath, src)
		ast.demoted, ast.demoteKind = classifyProtoDemotion(f.RelPath, sc.DemotePath)
		parsedFiles = append(parsedFiles, ast)
	}
	for i := range parsedFiles {
		fileByRel[parsedFiles[i].relPath] = &parsedFiles[i]
	}

	// Group .proto files by (dir, protoPackage).
	type pkgKey struct {
		dir string
		pkg string
	}
	pkgGroups := make(map[pkgKey]*protoPkgAcc)

	for _, pf := range parsedFiles {
		pkgLabel := pf.pkg
		if pkgLabel == "" {
			if pf.dir == "." {
				pkgLabel = "proto"
			} else {
				pkgLabel = path.Base(pf.dir)
			}
		}
		k := pkgKey{dir: pf.dir, pkg: pkgLabel}
		acc, ok := pkgGroups[k]
		if !ok {
			acc = &protoPkgAcc{
				dir:             pf.dir,
				pkgName:         pkgLabel,
				exports:         make(map[string]bool),
				referencedTypes: make(map[string]bool),
			}
			pkgGroups[k] = acc
		}
		if pf.demoted {
			acc.hasDemoted = true
			if acc.demoteKind == "" || pf.demoteKind == "mock" {
				acc.demoteKind = pf.demoteKind
			}
		} else {
			acc.hasNonDemoted = true
		}
		if len(pf.services) > 0 {
			acc.hasServices = true
		}
		acc.files = append(acc.files, pf)
	}

	keys := make([]pkgKey, 0, len(pkgGroups))
	for k := range pkgGroups {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b pkgKey) int {
		if c := strings.Compare(a.dir, b.dir); c != 0 {
			return c
		}
		return strings.Compare(a.pkg, b.pkg)
	})

	modSeen := make(map[string]bool)
	depSeen := make(map[string]bool)

	for _, k := range keys {
		acc := pkgGroups[k]
		pkgDemoted := !acc.hasNonDemoted && acc.hasDemoted
		demoteReason := ""
		if dirDemoted, reason := classifyProtoDemotion(acc.dir, sc.DemotePath); dirDemoted {
			pkgDemoted = true
			demoteReason = reason
		} else if pkgDemoted {
			demoteReason = acc.demoteKind
			if demoteReason == "" {
				demoteReason = "test"
			}
		}

		for _, pf := range acc.files {
			fileDemoted := pkgDemoted || pf.demoted

			// Record ModuleFact for option go_package when present.
			if pf.goPackage != "" {
				goPkgName := cleanGoPackageOption(pf.goPackage)
				modKey := goPkgName + "|" + pf.relPath
				if !modSeen[modKey] {
					modSeen[modKey] = true
					detail := formatProtoModuleDetail(pf)
					sc.Facts.Modules = append(sc.Facts.Modules, facts.ModuleFact{
						Name:     goPkgName,
						Language: "protobuf",
						Path:     pf.relPath,
						Detail:   detail,
					})
				}
			}

			// Record message definitions into package exports.
			for _, msg := range pf.messages {
				acc.exports[msg] = true
			}

			// Record gRPC services and interfaces.
			for _, svc := range pf.services {
				acc.exports[svc.name] = true
				methods := make([]string, 0, len(svc.rpcs))
				for _, rpc := range svc.rpcs {
					methods = append(methods, formatProtoRPCMethod(rpc))
					if rpc.requestType != "" {
						acc.referencedTypes[rpc.requestType] = true
					}
					if rpc.responseType != "" {
						acc.referencedTypes[rpc.responseType] = true
					}
				}

				svcName := svc.name
				if pf.pkg != "" {
					svcName = pf.pkg + "." + svc.name
				}
				sc.Facts.Services = append(sc.Facts.Services, facts.ServiceFact{
					Name:     svcName,
					Kind:     "grpc",
					Path:     pf.relPath,
					Protocol: "grpc",
					Methods:  methods,
					Demoted:  fileDemoted,
				})

				ifacePkg := pf.pkg
				if ifacePkg == "" {
					ifacePkg = pf.dir
				}
				sc.Facts.Interfaces = append(sc.Facts.Interfaces, facts.InterfaceFact{
					Name:    svc.name,
					Package: ifacePkg,
					Path:    pf.relPath,
					Methods: methods,
					Demoted: fileDemoted,
				})
			}

			// Record proto import dependencies.
			fromPkg := pf.pkg
			if fromPkg == "" {
				fromPkg = pf.relPath
			}
			for _, imp := range pf.imports {
				if isWellKnownProtoImport(imp) {
					continue
				}
				targetAST := resolveProtoImport(imp, pf.dir, parsedFiles, fileByRel)
				var toPkg string
				var targetDemoted bool
				if targetAST != nil {
					toPkg = targetAST.pkg
					if toPkg == "" {
						toPkg = targetAST.relPath
					}
					targetDemoted = targetAST.demoted
				} else {
					normImp, err := facts.NormalizeRelPath(imp)
					if err != nil {
						toPkg = imp
					} else {
						toPkg = normImp
					}
				}
				if toPkg == "" || toPkg == fromPkg {
					continue
				}
				edgeDemoted := fileDemoted || targetDemoted
				depKey := fromPkg + "|" + toPkg + "|proto_import|" + pf.relPath
				if !depSeen[depKey] {
					depSeen[depKey] = true
					sc.Facts.Dependencies = append(sc.Facts.Dependencies, facts.DependencyEdge{
						From:    fromPkg,
						To:      toPkg,
						Kind:    "proto_import",
						Path:    pf.relPath,
						Demoted: edgeDemoted,
					})
				}
			}
		}

		exports := make([]string, 0, len(acc.exports))
		for exp := range acc.exports {
			exports = append(exports, exp)
		}
		slices.Sort(exports)

		role := "schema"
		switch {
		case pkgDemoted:
			role = demoteReason
		case acc.hasServices:
			role = "rpc"
		}

		sc.Facts.Packages = append(sc.Facts.Packages, facts.PackageFact{
			Name:         acc.pkgName,
			ImportPath:   acc.pkgName,
			Path:         acc.dir,
			Language:     "protobuf",
			Role:         role,
			Demoted:      pkgDemoted,
			DemoteReason: demoteReason,
			Exports:      exports,
		})
	}

	return nil
}

func parseBufYAML(relPath string, data []byte, repoFallback string) facts.ModuleFact {
	var raw struct {
		Version string `yaml:"version"`
		Name    string `yaml:"name"`
	}
	_ = yaml.Unmarshal(data, &raw)

	name := strings.TrimSpace(raw.Name)
	if name == "" {
		dir := path.Dir(relPath)
		if dir == "." {
			name = repoFallback
			if name == "" {
				name = "protobuf"
			}
		} else {
			name = path.Base(dir)
		}
	}
	detail := ""
	if strings.TrimSpace(raw.Version) != "" {
		detail = "buf " + strings.TrimSpace(raw.Version)
	}
	return facts.ModuleFact{
		Name:     name,
		Language: "protobuf",
		Path:     relPath,
		Detail:   detail,
	}
}

func parseProtoBytes(relPath string, src []byte) protoFileAST {
	ast := protoFileAST{
		relPath: relPath,
		dir:     path.Dir(relPath),
	}
	tokens := tokenizeProto(src)
	p := &protoParser{tokens: tokens}
	p.parseFile(&ast)
	return ast
}

func tokenizeProto(src []byte) []protoToken {
	tokens := make([]protoToken, 0, len(src)/8)
	i := 0
	n := len(src)

	for i < n {
		b := src[i]

		// Whitespace.
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			i++
			continue
		}

		// Line comment.
		if b == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}

		// Block comment.
		if b == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i += 2
			continue
		}

		// String literal.
		if b == '"' || b == '\'' {
			quote := b
			i++
			var sb strings.Builder
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					sb.WriteByte(src[i+1])
					i += 2
					continue
				}
				if c == quote {
					i++
					break
				}
				sb.WriteByte(c)
				i++
			}
			// Merge adjacent string literals as Protobuf grammar permits.
			if len(tokens) > 0 && tokens[len(tokens)-1].kind == protoTokString {
				tokens[len(tokens)-1].val += sb.String()
			} else {
				tokens = append(tokens, protoToken{kind: protoTokString, val: sb.String()})
			}
			continue
		}

		// Punctuation.
		switch b {
		case '{', '}', '(', ')', ';', '=', '.', '<', '>', ',', '[', ']':
			tokens = append(tokens, protoToken{kind: protoTokPunct, val: string(b)})
			i++
			continue
		}

		// Identifier or number.
		if isProtoIdentChar(b) {
			start := i
			for i < n && isProtoIdentChar(src[i]) {
				i++
			}
			tokens = append(tokens, protoToken{kind: protoTokIdent, val: string(src[start:i])})
			continue
		}

		// Any other symbol (e.g. '-', ':') treated as single punct token.
		tokens = append(tokens, protoToken{kind: protoTokPunct, val: string(b)})
		i++
	}

	tokens = append(tokens, protoToken{kind: protoTokEOF})
	return tokens
}

func isProtoIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') ||
		b == '_'
}

type protoParser struct {
	tokens []protoToken
	pos    int
}

func (p *protoParser) peek() protoToken {
	if p.pos >= len(p.tokens) {
		return protoToken{kind: protoTokEOF}
	}
	return p.tokens[p.pos]
}

func (p *protoParser) next() protoToken {
	tok := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return tok
}

func (p *protoParser) matchPunct(val string) bool {
	tok := p.peek()
	if tok.kind == protoTokPunct && tok.val == val {
		p.pos++
		return true
	}
	return false
}

func (p *protoParser) matchIdent(val string) bool {
	tok := p.peek()
	if tok.kind == protoTokIdent && tok.val == val {
		p.pos++
		return true
	}
	return false
}

func (p *protoParser) parseQualifiedIdent() string {
	var parts []string
	// Allow optional leading '.' for fully qualified proto type references like .foo.bar.Baz.
	if p.matchPunct(".") {
		// strip leading dot for clean type naming
	}
	tok := p.peek()
	if tok.kind != protoTokIdent {
		return ""
	}
	parts = append(parts, p.next().val)
	for p.matchPunct(".") {
		nt := p.peek()
		if nt.kind != protoTokIdent {
			break
		}
		parts = append(parts, p.next().val)
	}
	return strings.Join(parts, ".")
}

func (p *protoParser) parseFile(ast *protoFileAST) {
	for p.peek().kind != protoTokEOF {
		tok := p.peek()
		if tok.kind != protoTokIdent {
			p.next()
			continue
		}

		switch tok.val {
		case "syntax", "edition":
			p.next()
			if p.matchPunct("=") {
				if valTok := p.peek(); valTok.kind == protoTokString {
					if tok.val == "syntax" {
						ast.syntax = valTok.val
					}
					p.next()
				}
			}
			p.skipStatement()

		case "package":
			p.next()
			pkg := p.parseQualifiedIdent()
			if pkg != "" {
				ast.pkg = pkg
			}
			p.skipStatement()

		case "import":
			p.next()
			// Optional "weak" or "public" modifier.
			if p.peek().kind == protoTokIdent && (p.peek().val == "public" || p.peek().val == "weak") {
				p.next()
			}
			if strTok := p.peek(); strTok.kind == protoTokString {
				ast.imports = append(ast.imports, strTok.val)
				p.next()
			}
			p.skipStatement()

		case "option":
			p.next()
			optName := p.parseOptionName()
			if optName == "go_package" && p.matchPunct("=") {
				if strTok := p.peek(); strTok.kind == protoTokString {
					ast.goPackage = strTok.val
					p.next()
				}
			}
			p.skipStatement()

		case "service":
			p.next()
			if svc, ok := p.parseService(); ok {
				ast.services = append(ast.services, svc)
			}

		case "message":
			p.next()
			p.parseMessage("", &ast.messages)

		case "enum", "extend":
			p.next()
			p.skipBlockOrStatement()

		default:
			p.next()
		}
	}
}

func (p *protoParser) parseOptionName() string {
	if p.matchPunct("(") {
		name := p.parseQualifiedIdent()
		p.matchPunct(")")
		if p.matchPunct(".") {
			sub := p.parseQualifiedIdent()
			if sub != "" {
				return name + "." + sub
			}
		}
		return name
	}
	return p.parseQualifiedIdent()
}

func (p *protoParser) parseService() (protoServiceSpec, bool) {
	nameTok := p.peek()
	if nameTok.kind != protoTokIdent {
		p.skipBlockOrStatement()
		return protoServiceSpec{}, false
	}
	svc := protoServiceSpec{name: p.next().val}
	if !p.matchPunct("{") {
		p.skipBlockOrStatement()
		return svc, true
	}

	for p.peek().kind != protoTokEOF {
		if p.matchPunct("}") {
			break
		}
		if p.matchIdent("rpc") {
			if rpc, ok := p.parseRPC(); ok {
				svc.rpcs = append(svc.rpcs, rpc)
			}
			continue
		}
		if p.matchIdent("option") {
			p.skipStatement()
			continue
		}
		p.next()
	}
	return svc, true
}

func (p *protoParser) parseRPC() (protoRPCSpec, bool) {
	nameTok := p.peek()
	if nameTok.kind != protoTokIdent {
		p.skipBlockOrStatement()
		return protoRPCSpec{}, false
	}
	rpc := protoRPCSpec{name: p.next().val}

	if p.matchPunct("(") {
		if p.matchIdent("stream") {
			rpc.clientStreaming = true
		}
		rpc.requestType = p.parseQualifiedIdent()
		for p.peek().kind != protoTokEOF && !p.matchPunct(")") {
			p.next()
		}
	}

	if p.matchIdent("returns") && p.matchPunct("(") {
		if p.matchIdent("stream") {
			rpc.serverStreaming = true
		}
		rpc.responseType = p.parseQualifiedIdent()
		for p.peek().kind != protoTokEOF && !p.matchPunct(")") {
			p.next()
		}
	}

	p.skipBlockOrStatement()
	return rpc, true
}

func (p *protoParser) parseMessage(prefix string, out *[]string) {
	nameTok := p.peek()
	if nameTok.kind != protoTokIdent {
		p.skipBlockOrStatement()
		return
	}
	msgName := p.next().val
	fullName := msgName
	if prefix != "" {
		fullName = prefix + "." + msgName
	}
	*out = append(*out, fullName)

	if !p.matchPunct("{") {
		p.skipBlockOrStatement()
		return
	}

	for p.peek().kind != protoTokEOF {
		if p.matchPunct("}") {
			break
		}
		if p.matchIdent("message") {
			p.parseMessage(fullName, out)
			continue
		}
		if p.matchIdent("enum") || p.matchIdent("oneof") || p.matchIdent("extend") || p.matchIdent("extensions") || p.matchIdent("reserved") || p.matchIdent("option") {
			p.skipBlockOrStatement()
			continue
		}
		if p.matchPunct("{") {
			p.skipBalancedBracesFromInside()
			continue
		}
		p.next()
	}
}

func (p *protoParser) skipStatement() {
	depth := 0
	for p.peek().kind != protoTokEOF {
		tok := p.next()
		if tok.kind == protoTokPunct {
			switch tok.val {
			case "{":
				depth++
			case "}":
				if depth > 0 {
					depth--
					if depth == 0 {
						// Option block ended; consume optional trailing semicolon.
						p.matchPunct(";")
						return
					}
				} else {
					return
				}
			case ";":
				if depth == 0 {
					return
				}
			}
		}
	}
}

func (p *protoParser) skipBlockOrStatement() {
	for p.peek().kind != protoTokEOF {
		tok := p.peek()
		if tok.kind == protoTokPunct {
			if tok.val == ";" {
				p.next()
				return
			}
			if tok.val == "{" {
				p.next()
				p.skipBalancedBracesFromInside()
				return
			}
			if tok.val == "}" {
				return
			}
		}
		p.next()
	}
}

func (p *protoParser) skipBalancedBracesFromInside() {
	depth := 1
	for p.peek().kind != protoTokEOF && depth > 0 {
		tok := p.next()
		if tok.kind == protoTokPunct {
			switch tok.val {
			case "{":
				depth++
			case "}":
				depth--
			}
		}
	}
}

func formatProtoRPCMethod(rpc protoRPCSpec) string {
	req := rpc.requestType
	if req == "" {
		req = "Request"
	}
	if rpc.clientStreaming {
		req = "stream " + req
	}

	resp := rpc.responseType
	if resp == "" {
		resp = "Response"
	}
	if rpc.serverStreaming {
		resp = "stream " + resp
	}

	return fmt.Sprintf("%s(%s) -> %s", rpc.name, req, resp)
}

func cleanGoPackageOption(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if idx := strings.IndexByte(trimmed, ';'); idx >= 0 {
		trimmed = strings.TrimSpace(trimmed[:idx])
	}
	return trimmed
}

func formatProtoModuleDetail(pf protoFileAST) string {
	var parts []string
	if pf.syntax != "" {
		parts = append(parts, "syntax="+pf.syntax)
	}
	if pf.pkg != "" {
		parts = append(parts, "package="+pf.pkg)
	}
	return strings.Join(parts, "; ")
}

func isWellKnownProtoImport(imp string) bool {
	return strings.HasPrefix(imp, "google/protobuf/")
}

func resolveProtoImport(
	imp string,
	fromDir string,
	allFiles []protoFileAST,
	byRel map[string]*protoFileAST,
) *protoFileAST {
	posixImp := strings.TrimSpace(strings.ReplaceAll(imp, "\\", "/"))
	if posixImp == "" || strings.HasPrefix(posixImp, "/") {
		return nil
	}

	if fromDir != "." && (strings.HasPrefix(posixImp, "./") || strings.HasPrefix(posixImp, "../")) {
		relCandidate := path.Clean(fromDir + "/" + posixImp)
		if normRel, err := facts.NormalizeRelPath(relCandidate); err == nil {
			if pf, ok := byRel[normRel]; ok {
				return pf
			}
		}
	}

	normImp, err := facts.NormalizeRelPath(posixImp)
	if err != nil {
		return nil
	}
	if pf, ok := byRel[normImp]; ok {
		return pf
	}

	if fromDir != "." {
		relCandidate := path.Clean(fromDir + "/" + normImp)
		if normRel, err := facts.NormalizeRelPath(relCandidate); err == nil {
			if pf, ok := byRel[normRel]; ok {
				return pf
			}
		}
	}

	// Suffix match for proto root prefixes (e.g. import "common/v1/types.proto" matching "proto/common/v1/types.proto").
	suffix := "/" + normImp
	var best *protoFileAST
	for i := range allFiles {
		pf := &allFiles[i]
		if strings.HasSuffix(pf.relPath, suffix) {
			if best == nil || len(pf.relPath) < len(best.relPath) {
				best = pf
			}
		}
	}
	return best
}

func classifyProtoDemotion(relPath string, demoteFn func(string) bool) (bool, string) {
	norm, err := facts.NormalizeRelPath(relPath)
	if err != nil {
		return false, ""
	}
	lower := strings.ToLower(norm)
	for _, seg := range strings.Split(lower, "/") {
		switch seg {
		case "mocks", "mock", "__mocks__", "testdata", "fixtures":
			return true, "mock"
		case "test", "tests", "__tests__":
			return true, "test"
		}
	}
	if demoteFn != nil && demoteFn(norm) {
		return true, "test"
	}
	return false, ""
}
