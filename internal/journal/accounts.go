package journal

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/brendanv/float/internal/hledger"
)

const accountsRelPath = "accounts.journal"

// AccountDeclaration is a parsed `account` directive from accounts.journal.
type AccountDeclaration struct {
	Name   string // full account name, e.g. "assets:checking"
	Closed bool   // directive itself carries the float-closed tag (not inherited from a parent)
	// AccountMetadata holds the values set on the directive itself (nil = no
	// such tag). internal/accountkind resolves inherited values.
	AccountMetadata
}

// AccountMetadata is an account's float-kind, float-liquid and
// float-credit-limit tag values. Read from a declaration, nil means the tag is
// absent (inherit from the parent) and "" that it is present but empty, which
// in hledger overrides an inherited value. Passed to SetAccountMetadata, nil
// leaves the tag unchanged and "" removes it.
type AccountMetadata struct {
	Kind        *string
	Liquid      *string
	CreditLimit *string
}

// accountDeclRe matches an `account` directive and captures its name. Like
// hledger, the name is non-blank runs separated by single spaces/tabs, ending
// at two or more consecutive blanks or end of line, so
// "account assets:bank checking  ; type:A" declares "assets:bank checking".
var accountDeclRe = regexp.MustCompile(`^account[ \t]+(\S+(?:[ \t]\S+)*)`)

// followingCommentRe matches an indented comment line. hledger reads tags from
// the ones directly under a directive as well as from its same-line comment.
var followingCommentRe = regexp.MustCompile(`^[ \t]+;`)

// commentTagRe matches the start of a tag: a name without blanks, colons or
// commas, then a colon. Only the first match in a comma-separated part of a
// comment is a tag; the rest of that part is its value.
var commentTagRe = regexp.MustCompile(`([^\s\p{Zs}:,]+):`)

// ValidateAccountName reports whether name can be written in an account
// directive and read back unchanged: a blank name, a line break, a comment
// marker or a run of blanks would end the name early or add other text to the
// journal.
func ValidateAccountName(name string) error {
	if name == "" {
		return errors.New("account name is required")
	}
	if strings.TrimSpace(name) != name || strings.Contains(name, "  ") {
		return fmt.Errorf("account name %q must not start or end with a space or contain consecutive spaces", name)
	}
	for _, r := range name {
		if r == ';' || unicode.IsControl(r) || (r != ' ' && unicode.IsSpace(r)) {
			return fmt.Errorf("account name %q must not contain semicolons, line breaks or tabs", name)
		}
	}
	return nil
}

// validateTagValue rejects text that would end a tag value early.
func validateTagValue(tag, value string) error {
	if strings.ContainsAny(value, ",;\r\n") {
		return fmt.Errorf("journal: %s value %q must not contain commas, semicolons or line breaks", tag, value)
	}
	return nil
}

// commentTag returns the value of tag in one line of comment text.
func commentTag(comment, tag string) (value string, ok bool) {
	for part := range strings.SplitSeq(comment, ",") {
		if m := commentTagRe.FindStringSubmatchIndex(part); m != nil && part[m[2]:m[3]] == tag {
			return strings.TrimSpace(part[m[1]:]), true
		}
	}
	return "", false
}

// setCommentTag sets tag to value in one line of comment text, or removes it
// when value is nil, leaving other text and tags as they are. An existing tag
// is replaced in place, a new one is added at the end.
func setCommentTag(comment, tag string, value *string) string {
	var parts []string
	written := value == nil
	text := tag + ":"
	if value != nil && *value != "" {
		text += " " + *value
	}
	for part := range strings.SplitSeq(comment, ",") {
		m := commentTagRe.FindStringSubmatchIndex(part)
		if m == nil || part[m[2]:m[3]] != tag {
			parts = append(parts, part)
			continue
		}
		before := part[:m[2]]
		if !written {
			parts = append(parts, before+text)
			written = true
		} else if strings.TrimSpace(before) != "" {
			parts = append(parts, strings.TrimRight(before, " \t"))
		}
	}
	out := strings.TrimRight(strings.Join(parts, ","), " \t")
	if written {
		return out
	}
	if strings.TrimSpace(out) == "" {
		return " " + text
	}
	return out + ", " + text
}

// splitDirectiveLine splits a line of an account directive (the directive
// itself or a comment line under it) into the text before the comment, the
// comment after ";", and the "\r" of a CRLF file. hasComment tells an empty
// comment from none.
func splitDirectiveLine(line string) (head, comment, eol string, hasComment bool) {
	if s, ok := strings.CutSuffix(line, "\r"); ok {
		line, eol = s, "\r"
	}
	// A ";" after a single blank is part of the account name, not a comment.
	nameEnd := 0
	if m := accountDeclRe.FindStringIndex(line); m != nil {
		nameEnd = m[1]
	}
	i := strings.IndexByte(line[nameEnd:], ';')
	if i < 0 {
		return line, "", eol, false
	}
	return line[:nameEnd+i], line[nameEnd+i+1:], eol, true
}

// directiveTag returns the value of tag on an account directive. block is the
// directive's line and the comment lines under it; the first occurrence wins,
// as in hledger.
func directiveTag(block []string, tag string) (value string, ok bool) {
	for _, line := range block {
		_, comment, _, _ := splitDirectiveLine(line)
		if value, ok := commentTag(comment, tag); ok {
			return value, true
		}
	}
	return "", false
}

// setDirectiveTag returns block (an account directive's line and the comment
// lines under it) with tag set to value, or removed when value is nil. An
// existing tag is replaced where it is, a new one goes in the same-line
// comment. Other comment text and tags (e.g. "type: A") are preserved; a
// comment left empty is dropped.
func setDirectiveTag(block []string, tag string, value *string) []string {
	hasTag := func(line string) bool {
		_, comment, _, _ := splitDirectiveLine(line)
		_, ok := commentTag(comment, tag)
		return ok
	}
	target := max(0, slices.IndexFunc(block, hasTag))
	out := make([]string, 0, len(block))
	for i, line := range block {
		var v *string
		if i == target {
			v = value
		}
		if v == nil && !hasTag(line) {
			out = append(out, line)
			continue
		}
		head, comment, eol, hasComment := splitDirectiveLine(line)
		updated := setCommentTag(comment, tag, v)
		switch {
		case strings.TrimSpace(updated) != "":
			if !hasComment {
				head = strings.TrimRight(head, " \t") + "  "
			}
			out = append(out, head+";"+updated+eol)
		case i == 0:
			out = append(out, strings.TrimRight(head, " \t")+eol)
		}
	}
	return out
}

// editAccountDirectives calls edit for every account directive in an
// accounts.journal's text and returns the text with each one replaced by the
// result (nil deletes it). block is the directive's line plus the indented
// comment lines directly under it, which belong to it.
func editAccountDirectives(text string, edit func(name string, block []string) []string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		m := accountDeclRe.FindStringSubmatch(lines[i])
		if m == nil {
			out = append(out, lines[i])
			i++
			continue
		}
		end := i + 1
		for end < len(lines) && followingCommentRe.MatchString(lines[end]) {
			end++
		}
		out = append(out, edit(m[1], lines[i:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

// readAccountsFile returns the text of accounts.journal, "" with exists=false
// if there is none.
func readAccountsFile(dataDir string) (text string, exists bool, err error) {
	data, err := os.ReadFile(filepath.Join(dataDir, accountsRelPath))
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("journal: read %s: %w", accountsRelPath, err)
	}
	return string(data), true, nil
}

func writeAccountsFile(dataDir, text string) error {
	if err := os.WriteFile(filepath.Join(dataDir, accountsRelPath), []byte(text), 0644); err != nil {
		return fmt.Errorf("journal: write %s: %w", accountsRelPath, err)
	}
	return nil
}

// ListAccountDeclarations reads accounts.journal and returns all parsed account directives.
// Returns an empty slice (not an error) if accounts.journal does not yet exist.
// Does NOT acquire txlock — safe to call concurrently with reads.
func ListAccountDeclarations(dataDir string) ([]AccountDeclaration, error) {
	text, _, err := readAccountsFile(dataDir)
	if err != nil {
		return nil, err
	}
	var decls []AccountDeclaration
	editAccountDirectives(text, func(name string, block []string) []string {
		tag := func(name string) *string {
			if value, ok := directiveTag(block, name); ok {
				return &value
			}
			return nil
		}
		decls = append(decls, AccountDeclaration{
			Name:   name,
			Closed: tag(hledger.ClosedAccountTag) != nil,
			AccountMetadata: AccountMetadata{
				Kind:        tag(hledger.KindAccountTag),
				Liquid:      tag(hledger.LiquidAccountTag),
				CreditLimit: tag(hledger.CreditLimitAccountTag),
			},
		})
		return block
	})
	return decls, nil
}

// AppendAccountDeclaration writes a new account directive to accounts.journal.
// Ensures accounts.journal exists and is included in main.journal (prepended before any other
// includes so account declarations are in scope for all transactions and prices).
// Does NOT acquire txlock — callers must wrap in txlock.Do().
func AppendAccountDeclaration(dataDir, name string) error {
	return appendAccountDirective(dataDir, "account "+name)
}

// appendAccountDirective appends one directive line to accounts.journal,
// creating the file and its main.journal include if needed. A missing final
// newline in the existing file is repaired so the new line stays separate.
func appendAccountDirective(dataDir, line string) error {
	if _, err := EnsureAccountsFile(dataDir); err != nil {
		return err
	}
	if _, err := EnsureAccountsInclude(dataDir); err != nil {
		return err
	}

	path := filepath.Join(dataDir, accountsRelPath)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("journal: read %s: %w", accountsRelPath, err)
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		line = "\n" + line
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("journal: open %s: %w", accountsRelPath, err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(line + "\n"); err != nil {
		return fmt.Errorf("journal: write %s: %w", accountsRelPath, err)
	}
	return nil
}

// RenameAccountDeclaration renames account directives in accounts.journal. It renames any
// declaration that is exactly oldName or starts with oldName+":" (sub-accounts).
// Returns an error if accounts.journal does not exist or no matching declaration is found.
// Does NOT acquire txlock — callers must wrap in txlock.Do().
func RenameAccountDeclaration(dataDir, oldName, newName string) error {
	text, exists, err := readAccountsFile(dataDir)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("journal: accounts.journal not found: %w", ErrNotFound)
	}
	found := false
	text = editAccountDirectives(text, func(name string, block []string) []string {
		renamed, ok := RenameAccountName(name, oldName, newName)
		if !ok {
			return block
		}
		found = true
		// Replace only the name so trailing comments/tags (type:, float-closed:) survive.
		m := accountDeclRe.FindStringSubmatchIndex(block[0])
		return append([]string{block[0][:m[2]] + renamed + block[0][m[3]:]}, block[1:]...)
	})
	if !found {
		return fmt.Errorf("journal: account declaration %q not found: %w", oldName, ErrNotFound)
	}
	return writeAccountsFile(dataDir, text)
}

// accountTag is one tag assignment for setAccountTags: a nil value removes it.
type accountTag struct {
	name  string
	value *string
}

// setAccountTags applies tags to every directive declaring account name and
// reports whether accounts.journal changed. An undeclared account is declared
// if any of the tags has a value.
func setAccountTags(dataDir, name string, tags []accountTag) (changed bool, err error) {
	apply := func(block []string) []string {
		for _, t := range tags {
			block = setDirectiveTag(block, t.name, t.value)
		}
		return block
	}
	text, _, err := readAccountsFile(dataDir)
	if err != nil {
		return false, err
	}
	found := false
	updated := editAccountDirectives(text, func(declared string, block []string) []string {
		if declared != name {
			return block
		}
		found = true
		return apply(block)
	})
	if !found {
		if !slices.ContainsFunc(tags, func(t accountTag) bool { return t.value != nil }) {
			return false, nil
		}
		return true, appendAccountDirective(dataDir, apply([]string{"account " + name})[0])
	}
	if updated == text {
		return false, nil
	}
	return true, writeAccountsFile(dataDir, updated)
}

// SetAccountClosed adds or removes the float-closed tag on name's directive in
// accounts.journal. Closing an undeclared account appends a new declaration
// carrying the tag; reopening an undeclared or already-open account is a no-op.
// Does NOT acquire txlock — callers must wrap in txlock.Do().
func SetAccountClosed(dataDir, name string, closed bool) error {
	tag := accountTag{name: hledger.ClosedAccountTag}
	if closed {
		tag.value = new(string)
	}
	_, err := setAccountTags(dataDir, name, []accountTag{tag})
	return err
}

// SetAccountMetadata sets or removes the float-kind, float-liquid and
// float-credit-limit tags on name's directive in accounts.journal (see
// AccountMetadata) and reports whether the file changed. Setting a tag on an
// undeclared account declares it; removing one from it is a no-op. The values
// are written as given: the caller checks that they make sense.
// Does NOT acquire txlock — callers must wrap in txlock.Do().
func SetAccountMetadata(dataDir, name string, m AccountMetadata) (changed bool, err error) {
	if err := ValidateAccountName(name); err != nil {
		return false, fmt.Errorf("journal: %w", err)
	}
	var tags []accountTag
	for _, t := range []accountTag{
		{hledger.KindAccountTag, m.Kind},
		{hledger.LiquidAccountTag, m.Liquid},
		{hledger.CreditLimitAccountTag, m.CreditLimit},
	} {
		if t.value == nil {
			continue
		}
		if err := validateTagValue(t.name, *t.value); err != nil {
			return false, err
		}
		if *t.value == "" {
			t.value = nil
		}
		tags = append(tags, t)
	}
	return setAccountTags(dataDir, name, tags)
}

// DeleteAccountDeclaration removes the account directive with the given name
// (and the comment lines under it) from accounts.journal.
// Returns an error if accounts.journal does not exist or the name is not found.
// Does NOT acquire txlock — callers must wrap in txlock.Do().
func DeleteAccountDeclaration(dataDir, name string) error {
	text, exists, err := readAccountsFile(dataDir)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("journal: accounts.journal not found: %w", ErrNotFound)
	}
	found := false
	text = editAccountDirectives(text, func(declared string, block []string) []string {
		if declared != name {
			return block
		}
		found = true
		return nil
	})
	if !found {
		return fmt.Errorf("journal: account declaration %q not found: %w", name, ErrNotFound)
	}
	return writeAccountsFile(dataDir, text)
}

// EnsureAccountsFile creates accounts.journal with a header comment if it doesn't exist.
// Returns whether the file was created.
// Exported so startup can call it before any AppendAccountDeclaration calls.
func EnsureAccountsFile(dataDir string) (bool, error) {
	path := filepath.Join(dataDir, accountsRelPath)
	if _, err := os.Stat(path); err == nil {
		return false, nil
	}
	header := "; float: account declarations\n"
	if err := os.WriteFile(path, []byte(header), 0644); err != nil {
		return false, fmt.Errorf("journal: create %s: %w", accountsRelPath, err)
	}
	return true, nil
}

// EnsureAccountsInclude ensures "include accounts.journal" appears in main.journal
// before any other include directives, so account declarations are in scope for
// all prices and transactions. Returns whether main.journal was modified.
// Exported so startup can call it directly.
func EnsureAccountsInclude(dataDir string) (bool, error) {
	mainPath := filepath.Join(dataDir, "main.journal")
	directive := "include " + accountsRelPath

	existing, err := os.ReadFile(mainPath)
	if err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("journal: read main.journal: %w", err)
	}

	lines := strings.Split(string(existing), "\n")
	for _, line := range lines {
		if strings.TrimSpace(line) == directive {
			return false, nil // already present
		}
	}

	// Prepend before the first include line (or at end if none).
	insertAt := 0
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "include ") {
			insertAt = i
			break
		}
		insertAt = i + 1
	}

	newLines := make([]string, 0, len(lines)+1)
	newLines = append(newLines, lines[:insertAt]...)
	newLines = append(newLines, directive)
	newLines = append(newLines, lines[insertAt:]...)

	content := strings.Join(newLines, "\n")
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := os.WriteFile(mainPath, []byte(content), 0644); err != nil {
		return false, err
	}
	return true, nil
}
