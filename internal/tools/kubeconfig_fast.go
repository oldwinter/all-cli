package tools

import (
	"bufio"
	"bytes"
	"io"
	"strings"
)

type kubeSection uint8

const (
	kubeSecRoot kubeSection = iota
	kubeSecSkip
	kubeSecContexts
	kubeSecUsers
)

type kubeUserSub uint8

const (
	kubeUserSubNone kubeUserSub = iota
	kubeUserSubUser
	kubeUserSubExec
	kubeUserSubAuthProvider
	kubeUserSubAuthConfig
)

type kubeFastParser struct {
	cfg           kubeconfigMeta
	sec           kubeSection
	hasContent    bool
	ctxItemIndent int
	ctxInBlock    bool
	ctxBlockInd   int
	usrItemIndent int
	usrSub        kubeUserSub
	usrBlockInd   int
	usrSubInd     int
	usrAuthCfgInd int
}

// parseKubeconfigMetaFastReader streams standard block-YAML kubeconfigs line by
// line using a fixed 32 KiB read buffer, avoiding multi-megabyte full-file
// allocations and yaml.v3 AST construction for clusters and certificate blobs.
// It returns ok=false when non-standard YAML/JSON syntax is encountered so the
// caller can fall back to yaml.Unmarshal with full fidelity.
func parseKubeconfigMetaFastReader(r io.Reader) (kubeconfigMeta, bool) {
	br := bufio.NewReaderSize(r, 32*1024)
	p := kubeFastParser{
		ctxItemIndent: -1,
		usrItemIndent: -1,
	}
	sawNonSpace := false

	for {
		line, eof, ok := readFastKubeLine(br, sawNonSpace && p.sec == kubeSecSkip)
		if !ok {
			return kubeconfigMeta{}, false
		}
		if line != nil {
			if !sawNonSpace {
				if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
					sawNonSpace = true
					if trimmed[0] == '{' || trimmed[0] == '[' {
						return kubeconfigMeta{}, false
					}
				}
			}
			if !p.feedLine(line) {
				return kubeconfigMeta{}, false
			}
		}
		if eof {
			break
		}
	}
	return p.cfg, true
}

func readFastKubeLine(br *bufio.Reader, canDrainLong bool) ([]byte, bool, bool) {
	line, err := br.ReadSlice('\n')
	if err == bufio.ErrBufferFull {
		if !canDrainLong {
			return nil, false, false
		}
		for err == bufio.ErrBufferFull {
			_, err = br.ReadSlice('\n')
		}
		if err != nil && err != io.EOF {
			return nil, false, false
		}
		return nil, err == io.EOF, true
	}
	if err != nil && err != io.EOF {
		return nil, false, false
	}
	return trimFastLineEnding(line), err == io.EOF, true
}

func trimFastLineEnding(line []byte) []byte {
	if n := len(line); n > 0 && line[n-1] == '\n' {
		line = line[:n-1]
	}
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	}
	return line
}

// parseKubeconfigMetaFast parses an in-memory kubeconfig byte slice.
func parseKubeconfigMetaFast(data []byte) (kubeconfigMeta, bool) {
	return parseKubeconfigMetaFastReader(bytes.NewReader(data))
}

func (p *kubeFastParser) feedLine(line []byte) bool {
	if len(line) == 0 {
		return true
	}
	if p.sec == kubeSecSkip && isIndentedOrListByte(line[0]) {
		return true
	}

	indent := leadingYAMLIndent(line)
	trimmed := bytes.TrimSpace(line[indent:])
	if len(trimmed) == 0 || trimmed[0] == '#' {
		return true
	}
	if indent == 0 {
		if handled, ok := p.feedIndentZero(trimmed); handled {
			return ok
		}
	}
	return p.feedSectionLine(indent, trimmed)
}

func isIndentedOrListByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '-' || b == '#'
}

func (p *kubeFastParser) feedIndentZero(trimmed []byte) (handled bool, ok bool) {
	if bytes.Equal(trimmed, []byte("---")) {
		return true, !p.hasContent
	}
	if bytes.Equal(trimmed, []byte("...")) || trimmed[0] == '%' {
		return true, false
	}
	if trimmed[0] != '-' {
		p.hasContent = true
		return true, p.feedRootLine(trimmed)
	}
	return false, true
}

func (p *kubeFastParser) feedSectionLine(indent int, trimmed []byte) bool {
	p.hasContent = true
	switch p.sec {
	case kubeSecSkip:
		return true
	case kubeSecContexts:
		return p.feedContextLine(indent, trimmed)
	case kubeSecUsers:
		return p.feedUserLine(indent, trimmed)
	default:
		return false
	}
}

func (p *kubeFastParser) feedRootLine(trimmed []byte) bool {
	key, rawVal, ok := splitYAMLKeyValue(trimmed)
	if !ok || bytes.Equal(key, []byte("<<")) {
		return false
	}
	switch string(key) {
	case "current-context":
		val, ok := parseFastYAMLScalar(rawVal)
		if !ok {
			return false
		}
		p.cfg.CurrentContext = val
		p.sec = kubeSecRoot
		return true
	case "contexts":
		return p.enterListSection(rawVal, kubeSecContexts)
	case "users":
		return p.enterListSection(rawVal, kubeSecUsers)
	default:
		p.sec = kubeSecSkip
		return true
	}
}

func (p *kubeFastParser) enterListSection(rawVal []byte, target kubeSection) bool {
	v := stripFastYAMLComment(bytes.TrimSpace(rawVal))
	if len(v) == 0 {
		p.sec = target
		return true
	}
	if bytes.Equal(v, []byte("[]")) || isFastYAMLNull(v) {
		p.sec = kubeSecRoot
		return true
	}
	return false
}

func (p *kubeFastParser) feedContextLine(indent int, trimmed []byte) bool {
	if isYAMLSeqItem(trimmed) {
		if p.ctxItemIndent == -1 {
			p.ctxItemIndent = indent
		}
		if indent != p.ctxItemIndent {
			return false
		}
		p.cfg.Contexts = append(p.cfg.Contexts, kubeContextMeta{})
		p.ctxInBlock = false
		rest := bytes.TrimSpace(trimmed[1:])
		if len(rest) == 0 || rest[0] == '#' {
			return true
		}
		return p.applyContextKV(indent+2, rest)
	}
	if len(p.cfg.Contexts) == 0 {
		return false
	}
	return p.applyContextKV(indent, trimmed)
}

func (p *kubeFastParser) applyContextKV(indent int, trimmed []byte) bool {
	key, rawVal, ok := splitYAMLKeyValue(trimmed)
	if !ok || bytes.Equal(key, []byte("<<")) {
		return false
	}
	cur := &p.cfg.Contexts[len(p.cfg.Contexts)-1]
	if p.ctxInBlock {
		if indent > p.ctxBlockInd {
			return applyContextSubKV(cur, key, rawVal)
		}
		p.ctxInBlock = false
	}
	return p.applyContextRootKV(cur, indent, key, rawVal)
}

func applyContextSubKV(cur *kubeContextMeta, key, rawVal []byte) bool {
	if !bytes.Equal(key, []byte("user")) {
		return true
	}
	val, ok := parseFastYAMLScalar(rawVal)
	if !ok {
		return false
	}
	cur.Context.User = val
	return true
}

func (p *kubeFastParser) applyContextRootKV(cur *kubeContextMeta, indent int, key, rawVal []byte) bool {
	switch string(key) {
	case "name":
		val, ok := parseFastYAMLScalar(rawVal)
		if !ok {
			return false
		}
		cur.Name = val
		return true
	case "context":
		v := bytes.TrimSpace(rawVal)
		if isFastYAMLBlockStart(v) {
			p.ctxInBlock = true
			p.ctxBlockInd = indent
			return true
		}
		if v[0] == '{' {
			user, ok := parseFastFlowUser(v)
			if !ok {
				return false
			}
			cur.Context.User = user
			return true
		}
		return isFastYAMLNull(v)
	default:
		return !hasFastYAMLSpecialStart(rawVal)
	}
}

func (p *kubeFastParser) feedUserLine(indent int, trimmed []byte) bool {
	if isYAMLSeqItem(trimmed) {
		if p.usrItemIndent == -1 {
			p.usrItemIndent = indent
		}
		if indent == p.usrItemIndent {
			p.cfg.Users = append(p.cfg.Users, kubeUserMeta{})
			p.usrSub = kubeUserSubNone
			rest := bytes.TrimSpace(trimmed[1:])
			if len(rest) == 0 || rest[0] == '#' {
				return true
			}
			return p.applyUserKV(indent+2, rest)
		}
		return len(p.cfg.Users) > 0 && p.usrSub != kubeUserSubNone && indent > p.usrBlockInd
	}
	if len(p.cfg.Users) == 0 {
		return false
	}
	return p.applyUserKV(indent, trimmed)
}

func (p *kubeFastParser) applyUserKV(indent int, trimmed []byte) bool {
	key, rawVal, ok := splitYAMLKeyValue(trimmed)
	if !ok || bytes.Equal(key, []byte("<<")) {
		return false
	}
	p.unwindUserSub(indent)
	cur := &p.cfg.Users[len(p.cfg.Users)-1]

	switch p.usrSub {
	case kubeUserSubNone:
		return p.applyUserRootKV(cur, indent, key, rawVal)
	case kubeUserSubUser:
		return p.applyUserAuthKV(cur, indent, key, rawVal)
	case kubeUserSubExec:
		return applyUserExecKV(cur, key, rawVal)
	case kubeUserSubAuthProvider:
		return p.applyUserAuthProviderKV(indent, key, rawVal)
	case kubeUserSubAuthConfig:
		return applyUserAuthConfigKV(cur, key, rawVal)
	default:
		return false
	}
}

func (p *kubeFastParser) unwindUserSub(indent int) {
	if p.usrSub == kubeUserSubAuthConfig && indent <= p.usrAuthCfgInd {
		p.usrSub = kubeUserSubAuthProvider
	}
	if (p.usrSub == kubeUserSubExec || p.usrSub == kubeUserSubAuthProvider) && indent <= p.usrSubInd {
		p.usrSub = kubeUserSubUser
	}
	if p.usrSub != kubeUserSubNone && indent <= p.usrBlockInd {
		p.usrSub = kubeUserSubNone
	}
}

func (p *kubeFastParser) applyUserRootKV(cur *kubeUserMeta, indent int, key, rawVal []byte) bool {
	switch string(key) {
	case "name":
		val, ok := parseFastYAMLScalar(rawVal)
		if !ok {
			return false
		}
		cur.Name = val
		return true
	case "user":
		v := bytes.TrimSpace(rawVal)
		if isFastYAMLBlockStart(v) {
			p.usrSub = kubeUserSubUser
			p.usrBlockInd = indent
			return true
		}
		return isFastYAMLEmptyMapOrNull(v)
	default:
		return !hasFastYAMLSpecialStart(rawVal)
	}
}

func (p *kubeFastParser) applyUserAuthKV(cur *kubeUserMeta, indent int, key, rawVal []byte) bool {
	k := string(key)
	if k == "exec" || k == "auth-provider" {
		v := bytes.TrimSpace(rawVal)
		if isFastYAMLBlockStart(v) {
			p.usrSubInd = indent
			if k == "exec" {
				p.usrSub = kubeUserSubExec
			} else {
				p.usrSub = kubeUserSubAuthProvider
			}
			return true
		}
		return isFastYAMLEmptyMapOrNull(v)
	}
	if target := userAuthBoolField(&cur.User, k); target != nil {
		return setFastYAMLBool(target, rawVal)
	}
	return !hasFastYAMLSpecialStart(rawVal)
}

func userAuthBoolField(u *kubeUserAuthMeta, key string) *yamlPresentBool {
	switch key {
	case "token":
		return &u.Token
	case "tokenFile":
		return &u.TokenFile
	case "client-certificate":
		return &u.ClientCertificate
	case "client-certificate-data":
		return &u.ClientCertificateData
	case "client-key":
		return &u.ClientKey
	case "client-key-data":
		return &u.ClientKeyData
	case "password":
		return &u.Password
	default:
		return nil
	}
}

func applyUserExecKV(cur *kubeUserMeta, key, rawVal []byte) bool {
	if !bytes.Equal(key, []byte("command")) {
		return true
	}
	present, ok := fastYAMLBytesPresent(rawVal)
	if !ok {
		return false
	}
	if cur.User.Exec == nil {
		cur.User.Exec = &kubeExecMeta{}
	}
	cur.User.Exec.Command = yamlPresentBool(present)
	return true
}

func (p *kubeFastParser) applyUserAuthProviderKV(indent int, key, rawVal []byte) bool {
	if !bytes.Equal(key, []byte("config")) {
		return true
	}
	v := bytes.TrimSpace(rawVal)
	if isFastYAMLBlockStart(v) {
		p.usrSub = kubeUserSubAuthConfig
		p.usrAuthCfgInd = indent
		return true
	}
	return isFastYAMLEmptyMapOrNull(v)
}

func applyUserAuthConfigKV(cur *kubeUserMeta, key, rawVal []byte) bool {
	var target *yamlPresentBool
	switch string(key) {
	case "access-token":
		ensureAuthProvider(cur)
		target = &cur.User.AuthProvider.Config.AccessToken
	case "id-token":
		ensureAuthProvider(cur)
		target = &cur.User.AuthProvider.Config.IDToken
	case "refresh-token":
		ensureAuthProvider(cur)
		target = &cur.User.AuthProvider.Config.RefreshToken
	case "client-secret":
		ensureAuthProvider(cur)
		target = &cur.User.AuthProvider.Config.ClientSecret
	default:
		return true
	}
	return setFastYAMLBool(target, rawVal)
}

func ensureAuthProvider(cur *kubeUserMeta) {
	if cur.User.AuthProvider == nil {
		cur.User.AuthProvider = &kubeAuthProviderMeta{}
	}
}

func setFastYAMLBool(dst *yamlPresentBool, rawVal []byte) bool {
	present, ok := fastYAMLBytesPresent(rawVal)
	if !ok {
		return false
	}
	*dst = yamlPresentBool(present)
	return true
}

func isFastYAMLBlockStart(v []byte) bool {
	return len(v) == 0 || v[0] == '#'
}

func isFastYAMLNull(v []byte) bool {
	return bytes.EqualFold(v, []byte("null")) || bytes.Equal(v, []byte("~"))
}

func isFastYAMLEmptyMapOrNull(v []byte) bool {
	return bytes.Equal(v, []byte("{}")) || isFastYAMLNull(v)
}

func leadingYAMLIndent(line []byte) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}

func isYAMLSeqItem(trimmed []byte) bool {
	return len(trimmed) > 0 && trimmed[0] == '-' && (len(trimmed) == 1 || trimmed[1] == ' ' || trimmed[1] == '\t')
}

func splitYAMLKeyValue(trimmed []byte) ([]byte, []byte, bool) {
	colon := bytes.IndexByte(trimmed, ':')
	if colon <= 0 {
		return nil, nil, false
	}
	if colon+1 < len(trimmed) && trimmed[colon+1] != ' ' && trimmed[colon+1] != '\t' {
		return nil, nil, false
	}
	key := bytes.TrimSpace(trimmed[:colon])
	if len(key) >= 2 && ((key[0] == '"' && key[len(key)-1] == '"') || (key[0] == '\'' && key[len(key)-1] == '\'')) {
		key = key[1 : len(key)-1]
	}
	return key, trimmed[colon+1:], true
}

func hasFastYAMLSpecialStart(rawVal []byte) bool {
	v := bytes.TrimSpace(rawVal)
	if len(v) == 0 {
		return false
	}
	switch v[0] {
	case '&', '*', '!', '|', '>', '[', '{':
		return true
	default:
		return false
	}
}

func stripFastYAMLComment(v []byte) []byte {
	if len(v) == 0 || v[0] == '#' {
		return nil
	}
	for i := 1; i < len(v); i++ {
		if v[i] == '#' && (v[i-1] == ' ' || v[i-1] == '\t') {
			return bytes.TrimSpace(v[:i])
		}
	}
	return v
}

// extractFastYAMLScalarBytes unquotes or trims a raw YAML scalar without
// allocating. It returns (innerBytes, wasQuoted, ok).
func extractFastYAMLScalarBytes(rawVal []byte) ([]byte, bool, bool) {
	v := bytes.TrimSpace(rawVal)
	if isFastYAMLBlockStart(v) {
		return nil, false, true
	}
	if hasFastYAMLSpecialStart(v) {
		return nil, false, false
	}
	if v[0] == '"' || v[0] == '\'' {
		quote := v[0]
		if quote == '"' && bytes.IndexByte(v, '\\') >= 0 {
			return nil, true, false
		}
		end := bytes.IndexByte(v[1:], quote)
		if end < 0 {
			return nil, true, false
		}
		rest := bytes.TrimSpace(v[end+2:])
		if len(rest) > 0 && rest[0] != '#' {
			return nil, true, false
		}
		return bytes.TrimSpace(v[1 : end+1]), true, true
	}
	return stripFastYAMLComment(v), false, true
}

func parseFastYAMLScalar(rawVal []byte) (string, bool) {
	val, quoted, ok := extractFastYAMLScalarBytes(rawVal)
	if !ok {
		return "", false
	}
	if len(val) == 0 || (!quoted && isFastYAMLNull(val)) {
		return "", true
	}
	return strings.TrimSpace(string(val)), true
}

// fastYAMLBytesPresent reports whether a raw YAML scalar slice represents a
// non-empty, non-null, non-false value without allocating a string copy.
func fastYAMLBytesPresent(rawVal []byte) (bool, bool) {
	val, quoted, ok := extractFastYAMLScalarBytes(rawVal)
	if !ok {
		return false, false
	}
	if len(val) == 0 {
		return false, true
	}
	if !quoted && (isFastYAMLNull(val) || bytes.EqualFold(val, []byte("false"))) {
		return false, true
	}
	return true, true
}

// parseFastFlowUser parses a single-line flow mapping like `{ user: prod-user }`
// and extracts the user field, returning ok=false on nested or malformed flow syntax.
func parseFastFlowUser(v []byte) (string, bool) {
	v = stripFastYAMLComment(v)
	if len(v) < 2 || v[0] != '{' || v[len(v)-1] != '}' {
		return "", false
	}
	inner := v[1 : len(v)-1]
	if bytes.IndexAny(inner, "{}[]") >= 0 {
		return "", false
	}
	var user string
	for _, entry := range bytes.Split(inner, []byte{','}) {
		entry = bytes.TrimSpace(entry)
		if len(entry) == 0 {
			continue
		}
		key, rawVal, ok := splitYAMLKeyValue(entry)
		if !ok {
			return "", false
		}
		if bytes.Equal(key, []byte("user")) {
			val, ok := parseFastYAMLScalar(rawVal)
			if !ok {
				return "", false
			}
			user = val
		}
	}
	return user, true
}
