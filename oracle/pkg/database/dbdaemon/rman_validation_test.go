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
	"context"
	"testing"

	dbdpb "github.com/GoogleCloudPlatform/elcarro-oracle-operator/oracle/pkg/agents/oracle"
)

func TestValidateRMANScriptAllowsLegitimateScripts(t *testing.T) {
	scripts := []struct {
		name   string
		script string
	}{
		{
			name: "physical backup template",
			script: `run {
				CONFIGURE SNAPSHOT CONTROLFILE NAME TO '/u03/app/oracle/rman/snapcf_GCLOUD.f';
				allocate channel disk1 device type disk;
				backup
					as compressed backupset
					check logical
					filesperset 10
					section size 1G
					incremental level 0
					to destination '/u03/app/oracle/rman'
					tag='bkp_20261202' (database)
					plus archivelog;
				backup
					to destination '/u03/app/oracle/rman'
					tag='bkp_20261202'
					(spfile) (current controlfile);
			}`,
		},
		{
			name:   "physical backup deletion",
			script: `delete noprompt backup tag='bkp_20261202';`,
		},
		{
			name:   "list backup of archivelog metadata",
			script: `list backup of archivelog all tag 'bkp_20261202';`,
		},
		{
			name: "standby clone from active database",
			script: `run {
				duplicate target database
				for standby
				from active database
				dorecover
				using compressed backupset
				section size 500M
				nofilenamecheck;
			}`,
		},
		{
			name: "standby clone from GCS staging dir",
			script: `run {
				duplicate target database
				for standby
				backup location '/u03/app/oracle/rman/staging'
				dorecover
				nofilenamecheck;
			}`,
		},
		{
			name: "physical restore statement",
			script: `run {
				startup force nomount;
				restore spfile to '/u02/app/oracle/oradata/GCLOUD/spfileGCLOUD.ora' from '/u03/rman/piece_nnsnf';
				shutdown immediate;
				startup nomount;
				restore controlfile from '/u03/rman/piece_ncnnf';
				startup mount;
			}
			reset database to incarnation 2;
			run {
				allocate channel disk1 device type disk;
				restore database;
				delete foreign archivelog all;
			}
			reset database to incarnation 3;`,
		},
		{
			name: "physical recover statement with SCN",
			script: `run {
				recover database until scn 1530961;
				alter database open resetlogs;
				alter pluggable database all open;
			}`,
		},
		{
			name: "physical recover statement with PITR time",
			script: `run {
				recover database until time "to_date('02-Jan-2006 15:04:05','DD-MON-YYYY HH24:MI:SS')";
				alter database open resetlogs;
				alter pluggable database all open;
			}`,
		},
		{
			name:   "catalog PITR redo logs",
			script: `catalog start with '/u03/app/oracle/rman/staging/pitr' noprompt;`,
		},
		{
			name:   "quoted path containing host substring and comments",
			script: "# comment mentioning host\ncatalog start with '/u03/host_dir/pitr' noprompt; -- trailing comment",
		},
	}

	for _, tc := range scripts {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateRMANScript(tc.script); err != nil {
				t.Errorf("validateRMANScript(%s) unexpected error: %v", tc.name, err)
			}
		})
	}
}

func TestValidateRMANScriptRejectsMaliciousScripts(t *testing.T) {
	cases := []struct {
		name   string
		script string
	}{
		{name: "direct host command", script: `host 'id > /tmp/pwned';`},
		{name: "uppercase HOST double quotes", script: `HOST "sh -c id";`},
		{name: "mixed case HoSt", script: "HoSt\t'id';"},
		{name: "host inside run block", script: `run { backup database; host 'id'; }`},
		{name: "host after semicolon no space", script: `list backup;host 'id';`},
		{name: "host on newline without semicolon", script: "list backup\nhost 'id'"},
		{name: "host fused with hash comment on continuation line", script: "list backup\nhost#comment\n'id';"},
		{name: "host after block comment", script: `/* harmless */host 'id';`},
		{name: "host after hash comment", script: "# comment\nhost 'id';"},
		{name: "bang shell escape", script: `!id`},
		{name: "bang inside run block", script: `run { !id }`},
		{name: "command file @ inclusion", script: `@/tmp/evil.rman`},
		{name: "command file @@ inclusion", script: `@@evil.rman`},
		{name: "RMAN sql command", script: `sql 'alter system set ...';`},
		{name: "RMAN sql inside run block", script: `run { sql 'begin null; end;'; }`},
		{name: "RMAN spool to file", script: `spool log to '/home/oracle/.bashrc';`},
		{name: "RMAN send passthrough", script: `send 'cmd';`},
		{name: "RMAN execute stored script", script: `execute script pwn;`},
		{name: "RMAN create stored script", script: `create script pwn { list backup; }`},
		{name: "unterminated single quote", script: `list backup tag 'unterminated;`},
		{name: "unterminated block comment", script: `/* unterminated list backup;`},
		{name: "unclosed run block", script: `run { list backup;`},
		{name: "nested run block", script: `run { run { list backup; } }`},
		{name: "nul byte", script: "list backup;\x00"},
		{name: "empty script", script: "   \n\t  "},
		{name: "comments only", script: "# just a comment\n-- another"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateRMANScript(tc.script); err == nil {
				t.Errorf("validateRMANScript(%s) succeeded for %q, want error", tc.name, tc.script)
			}
		})
	}
}

func TestRunRMANAndAsyncRejectInjectionBeforeExecution(t *testing.T) {
	s := &Server{}
	req := &dbdpb.RunRMANRequest{
		Scripts: []string{`host 'id > /tmp/pwned';`},
	}

	if _, err := s.RunRMAN(context.Background(), req); err == nil {
		t.Fatal("RunRMAN(host injection) succeeded, want error")
	}
	if _, err := s.RunRMANAsync(context.Background(), &dbdpb.RunRMANAsyncRequest{SyncRequest: req}); err == nil {
		t.Fatal("RunRMANAsync(host injection) succeeded, want error")
	}

	badTarget := &dbdpb.RunRMANRequest{
		Target:  "/\nmalicious",
		Scripts: []string{"list backup;"},
	}
	if _, err := s.RunRMAN(context.Background(), badTarget); err == nil {
		t.Fatal("RunRMAN(newline in target) succeeded, want error")
	}
}
