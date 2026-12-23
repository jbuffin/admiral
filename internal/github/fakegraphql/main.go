// Command fakegraphql answers `gh api graphql` for tests, from canned files, returning only what the query selects.
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type field struct {
	alias, name string
	args        map[string]any
	sel         []*field
	on          string // type condition of an inline or named fragment
}

type varRef string

type parser struct {
	toks  []string
	at    int
	frags map[string]*field
}

var token = regexp.MustCompile(`#[^\n]*|"(?:\\.|[^"\\])*"|\.\.\.|[A-Za-z_][A-Za-z0-9_]*|-?[0-9]+|[{}()\[\]:!$=@]`)

func die(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "fakegh graphql: "+format+"\n", a...)
	os.Exit(1)
}

func (p *parser) peek() string {
	if p.at >= len(p.toks) {
		return ""
	}
	return p.toks[p.at]
}

func (p *parser) next() string {
	t := p.peek()
	if t == "" {
		die("query ends early")
	}
	p.at++
	return t
}

func (p *parser) expect(t string) {
	if got := p.next(); got != t {
		die("expected %q, got %q", t, got)
	}
}

func (p *parser) document() []*field {
	var roots []*field
	for p.peek() != "" {
		switch p.peek() {
		case "fragment":
			p.next()
			name := p.next()
			p.expect("on")
			on := p.next()
			p.frags[name] = &field{on: on, sel: p.selection()}
		case "{":
			roots = append(roots, p.selection()...)
		case "query":
			for p.peek() != "{" {
				p.next()
			}
			roots = append(roots, p.selection()...)
		default:
			die("unsupported operation %q", p.peek())
		}
	}
	return roots
}

func (p *parser) selection() []*field {
	p.expect("{")
	var out []*field
	for p.peek() != "}" {
		if p.peek() == "..." {
			p.next()
			if p.peek() == "on" {
				p.next()
				on := p.next()
				out = append(out, &field{on: on, sel: p.selection()})
			} else {
				out = append(out, &field{name: "..." + p.next()})
			}
			continue
		}
		f := &field{name: p.next(), args: map[string]any{}}
		f.alias = f.name
		if p.peek() == ":" {
			p.next()
			f.name = p.next()
		}
		if p.peek() == "(" {
			p.next()
			for p.peek() != ")" {
				k := p.next()
				p.expect(":")
				f.args[k] = p.value()
			}
			p.next()
		}
		if p.peek() == "{" {
			f.sel = p.selection()
		}
		out = append(out, f)
	}
	p.next()
	return out
}

func (p *parser) value() any {
	switch t := p.next(); {
	case t == "$":
		return varRef(p.next())
	case t == "[":
		list := []any{}
		for p.peek() != "]" {
			list = append(list, p.value())
		}
		p.next()
		return list
	case t == "null":
		return nil
	case t == "true", t == "false":
		return t == "true"
	case t[0] == '"':
		var s string
		if err := json.Unmarshal([]byte(t), &s); err != nil {
			die("bad string %s", t)
		}
		return s
	default:
		if n, err := strconv.Atoi(t); err == nil {
			return n
		}
		return t
	}
}

// resolve replaces variables by their values and spreads by their fragments.
func (p *parser) resolve(fields []*field, vars map[string]any) []*field {
	var out []*field
	for _, f := range fields {
		if name, ok := strings.CutPrefix(f.name, "..."); ok {
			frag := p.frags[name]
			if frag == nil {
				die("unknown fragment %s", name)
			}
			f = frag
		}
		c := *f
		c.args = map[string]any{}
		for k, v := range f.args {
			c.args[k] = substitute(v, vars)
		}
		c.sel = p.resolve(f.sel, vars)
		out = append(out, &c)
	}
	return out
}

func substitute(v any, vars map[string]any) any {
	switch v := v.(type) {
	case varRef:
		return vars[string(v)]
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = substitute(v[i], vars)
		}
		return out
	}
	return v
}

type request struct {
	dir, host, query string
	vars             map[string]any
}

func parseArgs(dir string, argv []string) request {
	r := request{dir: dir, host: "github.com", vars: map[string]any{}}
	for i := 0; i < len(argv); i++ {
		switch a := argv[i]; a {
		case "--hostname":
			i++
			r.host = argv[i]
		case "-f", "-F", "--raw-field", "--field":
			i++
			k, v, _ := strings.Cut(argv[i], "=")
			var val any = v
			if a == "-F" || a == "--field" {
				if n, err := strconv.Atoi(v); err == nil {
					val = n
				} else if v == "true" || v == "false" {
					val = v == "true"
				} else if v == "null" {
					val = nil
				}
			}
			r.vars[k] = val
		case "--input":
			i++
			var body struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			dec := json.NewDecoder(os.Stdin)
			dec.UseNumber()
			if err := dec.Decode(&body); err != nil {
				die("bad --input body: %v", err)
			}
			r.vars["query"] = body.Query
			for k, v := range body.Variables {
				if n, ok := v.(json.Number); ok {
					i64, _ := n.Int64()
					v = int(i64)
				}
				r.vars[k] = v
			}
		}
	}
	r.query, _ = r.vars["query"].(string)
	return r
}

type obj = map[string]any

func readJSON(path string) (obj, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var v obj
	if err := json.Unmarshal(b, &v); err != nil {
		die("%s: %v", filepath.Base(path), err)
	}
	return v, true
}

var issueURL = regexp.MustCompile(`^https://[^/]+/([^/]+)/([^/]+)/(?:issues|pull)/([0-9]+)$`)

type server struct {
	request
	errors []obj
	failed bool // at least one field has errors, so gh would exit 1
	gates  []string
	index  map[string]obj // "owner/repo/number" to every field any answer gives for it
}

func (s *server) resp(name string) string { return filepath.Join(s.dir, "resp", name) }

func (s *server) buildIndex() {
	s.index = map[string]obj{}
	found := map[string][]obj{}
	paths, _ := filepath.Glob(s.resp("*.json"))
	sort.Strings(paths)
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, e := range v {
				walk(e)
			}
		case obj:
			u, _ := v["url"].(string)
			if m := issueURL.FindStringSubmatch(u); m != nil {
				k := strings.ToLower(m[1] + "/" + m[2] + "/" + m[3])
				found[k] = append(found[k], v)
			}
			for _, e := range v {
				walk(e)
			}
		}
	}
	for _, p := range paths {
		// Some canned answers, such as a token, are not JSON.
		b, _ := os.ReadFile(p)
		var v obj
		if json.Unmarshal(b, &v) == nil {
			walk(v)
		}
	}
	// The fullest mention of an issue wins, so a short blocker entry never hides its node.
	for k, mentions := range found {
		sort.SliceStable(mentions, func(i, j int) bool { return len(mentions[i]) > len(mentions[j]) })
		s.index[k] = obj{}
		for _, mention := range mentions {
			for name, val := range mention {
				if _, ok := s.index[k][name]; !ok {
					s.index[k][name] = val
				}
			}
		}
	}
}

func (s *server) fail(typ, msg string, path ...any) {
	s.errors = append(s.errors, obj{"type": typ, "path": path, "message": msg})
	s.failed = true
}

var cut = regexp.MustCompile(`^T([0-9]+)$`)

// page serves at most `first` of the nodes, so a query that never pages misses the rest, as on GitHub.
func page(v obj, f *field) obj {
	nodes, ok := v["nodes"].([]any)
	first, limited := f.args["first"].(int)
	if !ok || !limited {
		return v
	}
	offset := 0
	a, _ := f.args["after"].(string)
	if m := cut.FindStringSubmatch(a); m != nil {
		offset, _ = strconv.Atoi(m[1])
	}
	if offset == 0 && len(nodes) <= first {
		return v
	}
	out := obj{}
	for k, x := range v {
		out[k] = x
	}
	offset = min(offset, len(nodes))
	end := min(offset+first, len(nodes))
	out["nodes"] = nodes[offset:end]
	if end < len(nodes) {
		out["pageInfo"] = obj{"hasNextPage": true, "endCursor": "T" + strconv.Itoa(end)}
	}
	return out
}

func after(f *field) string {
	// "T<n>" is the cursor of a connection the fake itself cut, which reads the same file from the nth node on.
	if a, ok := f.args["after"].(string); ok && a != "" && !cut.MatchString(a) {
		return "_" + a
	}
	for _, c := range f.sel {
		if a := after(c); a != "" {
			return a
		}
	}
	return ""
}

func (s *server) exists(name string) bool {
	_, err := os.Stat(s.resp(name))
	return err == nil
}

func (s *server) searchKey(f *field) string {
	q, _ := f.args["query"].(string)
	key := "search"
	switch {
	case strings.Contains(q, "has:sub-issue"):
		key = "search_parents"
	case strings.Contains(q, "user:") && s.exists("search_user.json"):
		key = "search_user"
	case strings.Contains(q, "repo:") && s.exists("search_repo.json"):
		key = "search_repo"
	}
	return key + after(f)
}

func (s *server) gate(key string) {
	s.gates = append(s.gates, key)
	if b, err := os.ReadFile(s.resp(key + ".fail")); err == nil {
		s.wait()
		os.Stderr.Write(b)
		os.Exit(1)
	}
}

func (s *server) wait() {
	for _, key := range s.gates {
		g := filepath.Join(s.dir, "gate_"+key)
		if _, err := os.Stat(g + ".open"); err != nil {
			continue
		}
		if _, err := os.Stat(g + ".released"); err == nil {
			continue
		}
		reached, err := os.OpenFile(g+".reached", os.O_RDWR, 0)
		if err != nil {
			die("gate %s: %v", key, err)
		}
		reached.WriteString("\n")
		open, err := os.Open(g + ".open")
		if err != nil {
			die("gate %s: %v", key, err)
		}
		// One byte, so each waiter takes its own release line.
		open.Read(make([]byte, 1))
		open.Close()
		reached.Close()
	}
}

// issue answers repository(owner, name) { issueOrPullRequest | issue | pullRequest (number) }.
func (s *server) issue(owner, name string, f *field, path []any) any {
	number, _ := f.args["number"].(int)
	id := fmt.Sprintf("%s/%s/%d", owner, name, number)
	key := fmt.Sprintf("%s_%s_%d%s", owner, name, number, after(f))
	s.gate(key)
	notFound := func() any {
		s.fail("NOT_FOUND", fmt.Sprintf("Could not resolve to an issue or pull request with the number of %d.", number), path...)
		return nil
	}
	if s.exists(key + ".notfound") {
		return notFound()
	}
	if file, ok := readJSON(s.resp(key + ".json")); ok {
		data, _ := file["data"].(obj)
		repo, _ := data["repository"].(obj)
		if repo == nil {
			return notFound()
		}
		node, _ := repo["issueOrPullRequest"].(obj)
		if node == nil {
			return notFound()
		}
		return s.object(node, f.sel, path)
	}
	if after(f) == "" {
		if node := s.index[strings.ToLower(id)]; node != nil {
			return s.object(node, f.sel, path)
		}
	}
	die("no canned answer for %s", key)
	return nil
}

func (s *server) search(f *field, path []any) any {
	key := s.searchKey(f)
	s.gate(key)
	file, ok := readJSON(s.resp(key + ".json"))
	if !ok {
		die("no canned answer for %s", key)
	}
	data, _ := file["data"].(obj)
	conn, _ := data["search"].(obj)
	if conn == nil {
		die("%s.json has no data.search", key)
	}
	if _, ok := conn["issueCount"]; !ok {
		nodes, _ := conn["nodes"].([]any)
		conn["issueCount"] = len(nodes)
	}
	return s.object(page(conn, f), f.sel, path)
}

func (s *server) root(f *field) any {
	path := []any{f.alias}
	switch f.name {
	case "repository":
		owner, _ := f.args["owner"].(string)
		name, _ := f.args["name"].(string)
		if s.exists(owner + "_" + name + ".notfound") {
			s.fail("NOT_FOUND", fmt.Sprintf("Could not resolve to a Repository with the name '%s/%s'.", owner, name), path...)
			return nil
		}
		out := obj{}
		for _, c := range f.sel {
			switch c.name {
			case "issueOrPullRequest", "issue", "pullRequest":
				out[c.alias] = s.issue(owner, name, c, []any{f.alias, c.alias})
			case "nameWithOwner":
				out[c.alias] = owner + "/" + name
			case "__typename":
				out[c.alias] = "Repository"
			default:
				die("unknown field repository.%s", c.name)
			}
		}
		return out
	case "search":
		return s.search(f, path)
	case "nodes":
		ids, _ := f.args["ids"].([]any)
		out := []any{}
		for i, id := range ids {
			out = append(out, s.byURL(id, f.sel, []any{f.alias, i}))
		}
		return out
	case "node":
		return s.byURL(f.args["id"], f.sel, path)
	case "resource":
		return s.byURL(f.args["url"], f.sel, path)
	case "viewer":
		return s.object(obj{"login": "sam"}, f.sel, path)
	case "rateLimit":
		return s.object(obj{"cost": 1, "remaining": 4999, "limit": 5000, "nodeCount": 1, "resetAt": "2026-01-01T13:00:00Z"}, f.sel, path)
	}
	die("unknown field %s", f.name)
	return nil
}

func (s *server) byURL(id any, sel []*field, path []any) any {
	u, _ := id.(string)
	if m := issueURL.FindStringSubmatch(u); m != nil {
		key := fmt.Sprintf("%s_%s_%s", m[1], m[2], m[3])
		s.gate(key)
		k := strings.ToLower(m[1] + "/" + m[2] + "/" + m[3])
		if node := s.index[k]; node != nil && !s.exists(key+".notfound") {
			return s.object(node, sel, path)
		}
	}
	s.fail("NOT_FOUND", fmt.Sprintf("Could not resolve to a node with the global id of '%s'.", u), path...)
	return nil
}

func typename(v obj) string {
	if t, ok := v["__typename"].(string); ok {
		return t
	}
	u, _ := v["url"].(string)
	if strings.Contains(u, "/pull/") {
		return "PullRequest"
	}
	return "Issue"
}

var interfaces = map[string]bool{"Node": true, "UniformResourceLocatable": true, "Assignable": true, "Labelable": true}

func (s *server) object(v obj, sel []*field, path []any) obj {
	out := obj{}
	for _, f := range sel {
		if f.name == "" {
			if f.on == typename(v) || interfaces[f.on] {
				for k, x := range s.object(v, f.sel, path) {
					out[k] = merge(out[k], x)
				}
			}
			continue
		}
		val, ok := v[f.name]
		if !ok {
			val = s.fallback(v, f.name)
		}
		p := append(append([]any{}, path...), f.alias)
		switch x := val.(type) {
		case obj:
			val = s.object(page(connection(f.name, x), f), f.sel, p)
		case []any:
			list := []any{}
			for _, e := range x {
				if o, ok := e.(obj); ok {
					e = s.object(o, f.sel, p)
				}
				list = append(list, e)
			}
			val = list
		}
		out[f.alias] = merge(out[f.alias], val)
	}
	return out
}

func merge(a, b any) any {
	x, ok1 := a.(obj)
	y, ok2 := b.(obj)
	if !ok1 || !ok2 {
		return b
	}
	for k, v := range y {
		x[k] = merge(x[k], v)
	}
	return x
}

func connection(name string, v obj) obj {
	switch name {
	case "labels", "assignees", "blockedBy", "blocking", "subIssues":
		c := obj{}
		for k, x := range v {
			c[k] = x
		}
		nodes, _ := c["nodes"].([]any)
		if nodes == nil {
			c["nodes"] = []any{}
		}
		if _, ok := c["totalCount"]; !ok {
			c["totalCount"] = len(nodes)
		}
		if _, ok := c["pageInfo"]; !ok {
			c["pageInfo"] = obj{"hasNextPage": false, "endCursor": nil}
		}
		return c
	}
	return v
}

func (s *server) fallback(v obj, name string) any {
	u, _ := v["url"].(string)
	m := issueURL.FindStringSubmatch(u)
	switch name {
	case "__typename":
		return typename(v)
	case "id":
		return u
	case "number":
		if m != nil {
			n, _ := strconv.Atoi(m[3])
			return n
		}
	case "title":
		if m != nil {
			return "Issue " + m[3]
		}
	case "repository":
		if m != nil {
			return obj{"nameWithOwner": m[1] + "/" + m[2], "name": m[2], "owner": obj{"login": m[1]}}
		}
	case "state":
		return "OPEN"
	case "closed":
		state, _ := v["state"].(string)
		return state != "" && state != "OPEN"
	case "body":
		return ""
	case "updatedAt", "createdAt":
		return "2026-01-01T00:00:00Z"
	case "labels", "assignees", "blockedBy", "blocking", "subIssues":
		return obj{}
	case "subIssuesSummary":
		sub, _ := v["subIssues"].(obj)
		total := sub["totalCount"]
		if total == nil {
			total = 0
		}
		return obj{"total": total, "completed": 0, "percentCompleted": 0}
	case "nodes":
		return []any{}
	case "pageInfo":
		return obj{"hasNextPage": false, "endCursor": nil}
	case "hasNextPage":
		return false
	case "authorAssociation", "url", "name", "nameWithOwner", "owner", "login", "totalCount", "endCursor",
		"stateReason", "closedAt", "parent", "author", "total", "completed", "percentCompleted", "issueCount",
		"cost", "remaining", "resetAt", "limit", "nodeCount":
		return nil
	}
	die("unknown field %s", name)
	return nil
}

type loggedRoot struct {
	Field  string         `json:"field"`
	Alias  string         `json:"alias"`
	Args   map[string]any `json:"args"`
	Issues []int          `json:"issues,omitempty"`
	Paths  []string       `json:"paths"`
}

func paths(prefix string, sel []*field) []string {
	var out []string
	for _, f := range sel {
		if f.name == "" {
			out = append(out, paths(prefix, f.sel)...)
			continue
		}
		out = append(out, prefix+f.name)
		out = append(out, paths(prefix+f.name+".", f.sel)...)
	}
	return out
}

func (s *server) log(roots []*field) {
	var logged []loggedRoot
	for _, f := range roots {
		l := loggedRoot{Field: f.name, Alias: f.alias, Args: f.args, Paths: paths("", f.sel)}
		if f.name == "repository" {
			for _, c := range f.sel {
				if n, ok := c.args["number"].(int); ok {
					l.Issues = append(l.Issues, n)
				}
			}
		}
		logged = append(logged, l)
	}
	line, err := json.Marshal(obj{"host": s.host, "token": os.Getenv("GH_TOKEN") + os.Getenv("GH_ENTERPRISE_TOKEN"), "roots": logged})
	if err != nil {
		die("log: %v", err)
	}
	f, err := os.OpenFile(filepath.Join(s.dir, "graphql.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		die("log: %v", err)
	}
	defer f.Close()
	f.Write(append(line, '\n'))
}

// refuse rejects, with no data, the queries GitHub does: too many searches time out, and a literal past an Int is no query.
func refuse(roots []*field) {
	searches := 0
	for _, f := range roots {
		if f.name == "search" {
			searches++
		}
		for _, c := range f.sel {
			if n, ok := c.args["number"].(int); ok && n > math.MaxInt32 {
				msg := fmt.Sprintf("Argument 'number' has an invalid value (%d).", n)
				json.NewEncoder(os.Stdout).Encode(obj{"errors": []obj{{"message": msg}}})
				die("%s", msg)
			}
		}
	}
	if searches > 20 {
		fmt.Fprintln(os.Stderr, "gh: HTTP 502")
		os.Exit(1)
	}
}

// Usage: fakegraphql <state dir> api graphql [gh flags].
func main() {
	if len(os.Args) < 2 {
		die("want the state directory")
	}
	s := &server{request: parseArgs(os.Args[1], os.Args[2:])}
	p := &parser{frags: map[string]*field{}}
	for _, t := range token.FindAllString(s.query, -1) {
		if t[0] != '#' {
			p.toks = append(p.toks, t)
		}
	}
	roots := p.resolve(p.document(), s.vars)
	s.log(roots)

	if b, err := os.ReadFile(filepath.Join(s.dir, "graphql.fail")); err == nil {
		os.Stderr.Write(b)
		os.Exit(1)
	}
	// The marker's content, when it has any, is the error type, with a message that does not name the limit.
	if b, err := os.ReadFile(filepath.Join(s.dir, "ratelimit")); err == nil {
		typ, msg := "RATE_LIMITED", "API rate limit exceeded for user ID 1."
		if len(b) > 0 {
			typ, msg = string(b), "slow down"
		}
		json.NewEncoder(os.Stdout).Encode(obj{"errors": []obj{{"type": typ, "message": msg}}})
		fmt.Fprintln(os.Stderr, "gh: "+msg)
		os.Exit(1)
	}

	refuse(roots)

	// An answer that is itself an error is passed on as it is written.
	if len(roots) == 1 {
		var name string
		switch f := roots[0]; {
		case f.name == "search":
			name = s.searchKey(f)
		case f.name == "repository" && len(f.sel) == 1:
			name = fmt.Sprintf("%v_%v_%v%s", f.args["owner"], f.args["name"], f.sel[0].args["number"], after(f))
		}
		if file, ok := readJSON(s.resp(name + ".json")); ok && file["errors"] != nil && !s.exists(name+".fail") {
			s.gate(name)
			s.wait()
			b, _ := os.ReadFile(s.resp(name + ".json"))
			os.Stdout.Write(b)
			return
		}
	}

	s.buildIndex()
	// The checkerror marker fails every search of a change check, whose aliases are a0, a1 and so on.
	_, noSearch := os.Stat(filepath.Join(s.dir, "checkerror"))
	data := obj{}
	for _, f := range roots {
		if noSearch == nil && f.name == "search" && strings.HasPrefix(f.alias, "a") {
			s.fail("", "Something went wrong", f.alias)
			data[f.alias] = nil
			continue
		}
		data[f.alias] = s.root(f)
	}
	s.wait()
	out := obj{"data": data}
	if len(s.errors) > 0 {
		out["errors"] = s.errors
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		die("answer: %v", err)
	}
	if s.failed {
		fmt.Fprintf(os.Stderr, "gh: %v\n", s.errors[0]["message"])
		os.Exit(1)
	}
}
