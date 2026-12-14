// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package dbdaemon

import (
	"fmt"
	"strings"

	dbdpb "github.com/GoogleCloudPlatform/elcarro-oracle-operator/oracle/pkg/agents/oracle"
)

// allowedRMANCommands lists the RMAN top-level and RUN-block commands used by
// El Carro backup, restore, standby, and catalog workflows. Commands capable of
// OS command execution (HOST), arbitrary SQL (SQL), arbitrary file output
// (SPOOL), media-manager passthrough (SEND), or stored/external script
// execution are intentionally omitted.
var allowedRMANCommands = map[string]bool{
	"ALLOCATE":   true,
	"ALTER":      true,
	"BACKUP":     true,
	"CATALOG":    true,
	"CHANGE":     true,
	"CONFIGURE":  true,
	"CROSSCHECK": true,
	"DELETE":     true,
	"DUPLICATE":  true,
	"LIST":       true,
	"RECOVER":    true,
	"RELEASE":    true,
	"REPORT":     true,
	"RESET":      true,
	"RESTORE":    true,
	"RUN":        true,
	"SET":        true,
	"SHOW":       true,
	"SHUTDOWN":   true,
	"STARTUP":    true,
	"SWITCH":     true,
}

// forbiddenRMANTokens lists unquoted RMAN keywords rejected anywhere in a
// script, even if smuggled on a continuation line without a semicolon.
var forbiddenRMANTokens = map[string]bool{
	"HOST":  true,
	"SPOOL": true,
	"SQL":   true,
}

func validateRMANRequest(req *dbdpb.RunRMANRequest) error {
	if req == nil {
		return fmt.Errorf("RunRMAN request must not be nil")
	}
	if err := validateRMANArg("target", req.GetTarget()); err != nil {
		return err
	}
	if err := validateRMANArg("auxiliary", req.GetAuxiliary()); err != nil {
		return err
	}
	if err := validateRMANArg("tns_admin", req.GetTnsAdmin()); err != nil {
		return err
	}
	scripts := req.GetScripts()
	if len(scripts) < 1 {
		return fmt.Errorf("RunRMAN requires at least 1 script to run, provided: %d", len(scripts))
	}
	for i, script := range scripts {
		if err := validateRMANScript(script); err != nil {
			return fmt.Errorf("RunRMAN script[%d] rejected: %w", i, err)
		}
	}
	return nil
}

func validateRMANArg(name, val string) error {
	if strings.ContainsAny(val, "\x00\r\n") {
		return fmt.Errorf("RunRMAN %s must not contain NUL or newline characters", name)
	}
	return nil
}

// validateRMANScript lexes an RMAN script and rejects OS shell escapes
// (HOST, '!'), external command file inclusions ('@'), SQL/SPOOL commands,
// malformed quotes/comments, and any statement whose leading command is not in
// allowedRMANCommands.
func validateRMANScript(script string) error {
	if strings.ContainsRune(script, '\x00') {
		return fmt.Errorf("script must not contain NUL byte")
	}

	n := len(script)
	i := 0
	atStmtStart := true
	expectRunOpenBrace := false
	braceDepth := 0
	stmtCount := 0

	for i < n {
		ch := script[i]

		// Skip whitespace.
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			i++
			continue
		}

		// Skip RMAN '#' line comments.
		if ch == '#' {
			for i < n && script[i] != '\n' {
				i++
			}
			continue
		}

		// Skip '--' line comments.
		if ch == '-' && i+1 < n && script[i+1] == '-' {
			i += 2
			for i < n && script[i] != '\n' {
				i++
			}
			continue
		}

		// Skip '/* ... */' block comments.
		if ch == '/' && i+1 < n && script[i+1] == '*' {
			i += 2
			closed := false
			for i+1 < n {
				if script[i] == '*' && script[i+1] == '/' {
					i += 2
					closed = true
					break
				}
				i++
			}
			if !closed {
				return fmt.Errorf("unterminated block comment in RMAN script")
			}
			continue
		}

		// Expect '{' immediately after RUN.
		if expectRunOpenBrace {
			if ch != '{' {
				return fmt.Errorf("expected '{' after RUN in RMAN script")
			}
			expectRunOpenBrace = false
			braceDepth++
			atStmtStart = true
			i++
			continue
		}

		// Reject shell escape '!' and command file inclusion '@' outside quotes/comments.
		if ch == '!' {
			return fmt.Errorf("shell escape '!' is not permitted in RMAN script")
		}
		if ch == '@' {
			return fmt.Errorf("command file inclusion '@' is not permitted in RMAN script")
		}

		// Handle single- and double-quoted string literals.
		if ch == '\'' || ch == '"' {
			if atStmtStart {
				return fmt.Errorf("unexpected string literal at start of RMAN statement")
			}
			quote := ch
			i++
			closed := false
			for i < n {
				if script[i] == quote {
					if i+1 < n && script[i+1] == quote {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return fmt.Errorf("unterminated string literal in RMAN script")
			}
			continue
		}

		// Handle statement separators and RUN block braces.
		if ch == ';' {
			atStmtStart = true
			i++
			continue
		}
		if ch == '{' {
			return fmt.Errorf("unexpected '{' in RMAN script")
		}
		if ch == '}' {
			if braceDepth == 0 {
				return fmt.Errorf("unexpected '}' in RMAN script")
			}
			braceDepth--
			atStmtStart = true
			i++
			continue
		}

		// Lex unquoted identifiers / keywords.
		if isRMANIdentStart(ch) {
			start := i
			i++
			for i < n && isRMANIdentPart(script[i]) {
				i++
			}
			tok := strings.ToUpper(script[start:i])
			if forbiddenRMANTokens[tok] {
				return fmt.Errorf("disallowed RMAN command %q", tok)
			}
			if atStmtStart {
				if !allowedRMANCommands[tok] {
					return fmt.Errorf("disallowed RMAN command %q", tok)
				}
				stmtCount++
				if tok == "RUN" {
					if braceDepth > 0 {
						return fmt.Errorf("nested RUN block is not permitted in RMAN script")
					}
					expectRunOpenBrace = true
				}
				atStmtStart = false
			}
			continue
		}

		if atStmtStart {
			return fmt.Errorf("unexpected token %q at start of RMAN statement", string(ch))
		}
		i++
	}

	if expectRunOpenBrace || braceDepth != 0 {
		return fmt.Errorf("unclosed RUN block in RMAN script")
	}
	if stmtCount == 0 {
		return fmt.Errorf("RMAN script must contain at least one command")
	}
	return nil
}

func isRMANIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

// isRMANIdentPart intentionally excludes '#' so inline RMAN comments (for
// example "host#comment") cannot merge a forbidden keyword with a comment.
func isRMANIdentPart(b byte) bool {
	return isRMANIdentStart(b) || (b >= '0' && b <= '9') || b == '$'
}
