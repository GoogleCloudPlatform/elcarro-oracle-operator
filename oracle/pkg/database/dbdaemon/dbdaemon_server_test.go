// Copyright 2021 Google LLC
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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/ioutil"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/GoogleCloudPlatform/elcarro-oracle-operator/oracle/pkg/util"
	"github.com/godror/godror"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	dbdpb "github.com/GoogleCloudPlatform/elcarro-oracle-operator/oracle/pkg/agents/oracle"
)

func TestServerCreateDirs(t *testing.T) {
	ctx := context.Background()
	client, cleanup := newFakeDatabaseDaemonClient(t)
	defer cleanup()

	oldMask := syscall.Umask(0022)
	testDir, err := ioutil.TempDir("", "TestServerCreateDir")
	if err != nil {
		t.Fatalf("failed to create test dir: %v", err)
	}
	defer func() {
		syscall.Umask(oldMask)
		os.RemoveAll(testDir)
	}()
	testCases := []struct {
		name     string
		path     string
		perm     uint32
		wantPerm uint32
	}{
		{
			name:     "direct dir",
			path:     filepath.Join(testDir, "dir1"),
			perm:     0777,
			wantPerm: 0755,
		},
		{
			name:     "nested dirs",
			path:     filepath.Join(testDir, "dir2", "dir3"),
			perm:     0750,
			wantPerm: 0750,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := client.CreateDirs(ctx, &dbdpb.CreateDirsRequest{
				Dirs: []*dbdpb.CreateDirsRequest_DirInfo{
					{
						Path: tc.path,
						Perm: tc.perm,
					},
				},
			}); err != nil {
				t.Fatalf("dbdaemon.CreateDir failed: %v", err)
			}
			info, err := os.Stat(tc.path)
			if err != nil {
				t.Fatalf("dbdaemon.CreateDir os.Stat(%q) failed: %v", tc.path, err)
			}
			if !info.IsDir() {
				t.Errorf("dbdaemon.CreateDir got file %q, want dir", tc.path)
			}
			// the API set perm before umask , https://github.com/golang/go/issues/15210
			if info.Mode().Perm() != os.FileMode(tc.wantPerm) {
				t.Errorf("dbdaemon.CreateDir got file perm %q, want perm %q", info.Mode().Perm(), os.FileMode(tc.wantPerm))
			}
		})
	}
}

func TestServerReadDir(t *testing.T) {
	client, cleanup := newFakeDatabaseDaemonClient(t)
	defer cleanup()
	ctx := context.Background()

	testDir, err := ioutil.TempDir("", "TestServerReadDir")
	if err != nil {
		t.Fatalf("failed to create test dir: %v", err)
	}
	defer os.RemoveAll(testDir)
	testCases := []struct {
		name         string
		path         string
		recursive    bool
		dirs         []string
		files        []string
		wantCurrPath string
		wantSubPaths []string
	}{
		{
			name:         "file",
			path:         filepath.Join(testDir, "test1"),
			wantCurrPath: filepath.Join(testDir, "test1"),
		},
		{
			name:         "dir without content",
			path:         filepath.Join(testDir, "dir1"),
			wantCurrPath: filepath.Join(testDir, "dir1"),
		},
		{
			name:      "dir with contents recursive",
			path:      filepath.Join(testDir, "dir2"),
			recursive: true,
			dirs: []string{
				filepath.Join(testDir, "dir2", "dir3"),
				filepath.Join(testDir, "dir2", "dir3", "dir4"),
			},
			files: []string{
				filepath.Join(testDir, "dir2", "test2"),
				filepath.Join(testDir, "dir2", "dir3", "test3"),
				filepath.Join(testDir, "dir2", "dir3", "dir4", "test4"),
			},
			wantCurrPath: filepath.Join(testDir, "dir2"),
			wantSubPaths: []string{
				filepath.Join(testDir, "dir2/dir3"),
				filepath.Join(testDir, "dir2/dir3/dir4"),
				filepath.Join(testDir, "dir2/dir3/dir4/test4"),
				filepath.Join(testDir, "dir2/dir3/test3"),
				filepath.Join(testDir, "dir2/test2"),
			},
		},
		{
			name: "dir with contents not recursive",
			path: filepath.Join(testDir, "dir5"),
			dirs: []string{
				filepath.Join(testDir, "dir5", "dir3"),
				filepath.Join(testDir, "dir5", "dir3", "dir4"),
			},
			files: []string{
				filepath.Join(testDir, "dir5", "test2"),
				filepath.Join(testDir, "dir5", "dir3", "test3"),
				filepath.Join(testDir, "dir5", "dir3", "dir4", "test4"),
			},
			wantCurrPath: filepath.Join(testDir, "dir5"),
			wantSubPaths: []string{
				filepath.Join(testDir, "dir5/dir3"),
				filepath.Join(testDir, "dir5/test2"),
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.MkdirAll(tc.path, 0755); err != nil {
				t.Fatalf("dbdaemon.DeleteDir failed to create test dir: %v", err)
			}
			for _, dir := range tc.dirs {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatalf("dbdaemon.DeleteDir failed to create test dir: %v", err)
				}
			}
			for _, file := range tc.files {
				f, err := os.Create(file)
				f.Close()
				if err != nil {
					t.Fatalf("dbdaemon.ReadDir failed to create test file: %v", err)
				}
			}

			resp, err := client.ReadDir(ctx, &dbdpb.ReadDirRequest{
				Path:      tc.path,
				Recursive: tc.recursive,
			})
			if err != nil {
				t.Fatalf("dbdaemon.ReadDir failed: %v", err)
			}
			gotCurrPath := resp.CurrPath.AbsPath
			var gotSubPaths []string
			for _, sp := range resp.SubPaths {
				gotSubPaths = append(gotSubPaths, sp.AbsPath)
			}
			if gotCurrPath != tc.wantCurrPath {
				t.Errorf("dbdaemon.ReadDir curr path %s, want %s", gotCurrPath, tc.wantCurrPath)
			}
			if diff := cmp.Diff(tc.wantSubPaths, gotSubPaths); diff != "" {
				t.Errorf("dbdaemon.ReadDir sub paths got unexpected files/dirs: -want +got %v", diff)
			}
			// verify fileInfo
			verifyPaths := append(tc.wantSubPaths, tc.wantCurrPath)
			gotInfo := append(resp.SubPaths, resp.CurrPath)
			for i, path := range verifyPaths {
				info, err := os.Stat(path)
				if err != nil {
					t.Errorf("dbdaemon.ReadDir os.Stat(%q) failed: %v", path, err)
					continue
				}
				if gotInfo[i].Name != info.Name() {
					t.Errorf("dbdaemon.ReadDir sub path %q, got name %v, want %v", path, gotInfo[i].Name, info.Name())
				}
				if gotInfo[i].Size != info.Size() {
					t.Errorf("dbdaemon.ReadDir sub path %q, got size %v, want %v", path, gotInfo[i].Size, info.Size())
				}
				if os.FileMode(gotInfo[i].Mode) != info.Mode() {
					t.Errorf("dbdaemon.ReadDir sub path %q, got mode %v, want %v", path, os.FileMode(gotInfo[i].Mode), info.Mode())
				}
				if gotInfo[i].IsDir != info.IsDir() {
					t.Errorf("dbdaemon.ReadDir sub path %q, got isDir %v, want %v", path, gotInfo[i].IsDir, info.IsDir())
				}
				if gotInfo[i].AbsPath != path {
					t.Errorf("dbdaemon.ReadDir sub path %q, got abs path %v, want %v", path, gotInfo[i].AbsPath, path)
				}
			}
		})
	}
}

func TestServerDeleteDir(t *testing.T) {
	ctx := context.Background()
	client, cleanup := newFakeDatabaseDaemonClient(t)
	defer cleanup()

	testDir, err := ioutil.TempDir("", "TestServerDeleteDir")
	if err != nil {
		t.Fatalf("failed to create test dir: %v", err)
	}
	defer os.RemoveAll(testDir)
	testCases := []struct {
		name  string
		path  string
		force bool
		files []string
		dirs  []string
	}{
		{
			name: "dir without content",
			path: filepath.Join(testDir, "dir1"),
		},
		{
			name:  "dir without content",
			force: true,
			path:  filepath.Join(testDir, "dir2"),
		},
		{
			name:  "dir with contents",
			path:  filepath.Join(testDir, "dir3"),
			force: true,
			files: []string{filepath.Join(testDir, "dir3", "test1")},
			dirs:  []string{filepath.Join(testDir, "dir3", "dir4")},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.MkdirAll(tc.path, 0755); err != nil {
				t.Fatalf("dbdaemon.DeleteDir failed to create test dir: %v", err)
			}
			for _, file := range tc.files {
				f, err := os.Create(file)
				f.Close()
				if err != nil {
					t.Fatalf("dbdaemon.DeleteDir failed to create test file: %v", err)
				}
			}
			for _, dir := range tc.dirs {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatalf("dbdaemon.DeleteDir failed to create test dir: %v", err)
				}
			}
			if _, err := client.DeleteDir(ctx, &dbdpb.DeleteDirRequest{
				Path:  tc.path,
				Force: tc.force,
			}); err != nil {
				t.Fatalf("dbdaemon.DeleteDir failed: %v", err)
			}
			if _, err := os.Stat(tc.path); !os.IsNotExist(err) {
				t.Fatalf("dbdaemon.DeleteDir got %q exists, want not exists", tc.path)
			}
		})
	}
}

func TestServerDeleteDirErrors(t *testing.T) {
	ctx := context.Background()
	client, cleanup := newFakeDatabaseDaemonClient(t)
	defer cleanup()

	testDir, err := ioutil.TempDir("", "TestServerDeleteDirErrors")
	if err != nil {
		t.Fatalf("failed to create test dir: %v", err)
	}
	defer os.RemoveAll(testDir)
	testCases := []struct {
		name  string
		path  string
		files []string
		dirs  []string
	}{
		{
			name:  "dir with files contents",
			path:  filepath.Join(testDir, "dir1"),
			files: []string{filepath.Join(testDir, "dir1", "test1")},
		},
		{
			name: "dir with dirs contents",
			path: filepath.Join(testDir, "dir2"),
			dirs: []string{filepath.Join(testDir, "dir2", "dir3")},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.MkdirAll(tc.path, 0755); err != nil {
				t.Fatalf("dbdaemon.DeleteDir failed to create test dir: %v", err)
			}
			for _, file := range tc.files {
				f, err := os.Create(file)
				f.Close()
				if err != nil {
					t.Fatalf("dbdaemon.DeleteDir failed to create test file: %v", err)
				}
			}
			for _, dir := range tc.dirs {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatalf("dbdaemon.DeleteDir failed to create test dir: %v", err)
				}
			}
			if _, err := client.DeleteDir(ctx, &dbdpb.DeleteDirRequest{
				Path: tc.path,
			}); err == nil {
				t.Errorf("dbdaemon.DeleteDir succeeded, want not-nil err")
			}
			// double check the dir still exists
			if _, err := os.Stat(tc.path); err != nil {
				t.Fatalf("dbdaemon.DeleteDir failed and got %q not exists, want exists", tc.path)
			}
		})
	}
}

func newFakeDatabaseDaemonClient(t *testing.T) (dbdpb.DatabaseDaemonClient, func()) {
	t.Helper()
	grpcSvr := grpc.NewServer()

	dbdpb.RegisterDatabaseDaemonServer(grpcSvr, &Server{})
	lis := bufconn.Listen(2 * 1024 * 1024)
	go grpcSvr.Serve(lis)

	dbdConn, err := grpc.Dial("test",
		grpc.WithInsecure(),
		grpc.WithContextDialer(
			func(ctx context.Context, s string) (conn net.Conn, err error) {
				return lis.Dial()
			}),
	)
	if err != nil {
		t.Fatalf("failed to dial to dbDaemon: %v", err)
	}
	return dbdpb.NewDatabaseDaemonClient(dbdConn), func() {
		dbdConn.Close()
		grpcSvr.GracefulStop()
	}
}

func TestServerString(t *testing.T) {
	password := "myPassword456"
	s := Server{
		hostName:   "hostnameValue",
		pdbConnStr: fmt.Sprintf("username/%v@localhost:6021/GCLOUD.GCE", password),
	}

	stringVal := s.String()
	if strings.Contains(stringVal, password) {
		t.Errorf("server.String() got password in string %v, want string without password %v", stringVal, password)
	}
}

// Mock DB ('dbdaemon' interface)
type mockDB struct {
	setDatabaseUpgradeModeCount int
	openPDBsCount               int
}

func (m mockDB) shutdownDatabase(ctx context.Context, mode godror.ShutdownMode) error {
	panic("implement me")
}

func (m mockDB) startupDatabase(ctx context.Context, mode godror.StartupMode, s string) error {
	panic("implement me")
}

func (m *mockDB) setDatabaseUpgradeMode(ctx context.Context) error {
	m.setDatabaseUpgradeModeCount++
	return nil
}

func (m *mockDB) openPDBs(ctx context.Context) error {
	m.openPDBsCount++
	return nil
}

func (m mockDB) runSQL(ctx context.Context, i []string, b bool, b2 bool, database oracleDatabase) ([]string, error) {
	panic("implement me")
}

func (m mockDB) runQuery(ctx context.Context, i []string, database oracleDatabase) ([]string, error) {
	panic("implement me")
}

// Mock dbdaemon_proxy client
type mockDatabaseDaemonProxyClient struct {
	startupCount  int
	shutdownCount int
}

func (m *mockDatabaseDaemonProxyClient) BounceDatabase(ctx context.Context, in *dbdpb.BounceDatabaseRequest, opts ...grpc.CallOption) (*dbdpb.BounceDatabaseResponse, error) {
	if in.Operation == dbdpb.BounceDatabaseRequest_STARTUP {
		m.startupCount++
	} else if in.Operation == dbdpb.BounceDatabaseRequest_SHUTDOWN {
		m.shutdownCount++
	}
	return new(dbdpb.BounceDatabaseResponse), nil
}

func (m *mockDatabaseDaemonProxyClient) BounceListener(ctx context.Context, in *dbdpb.BounceListenerRequest, opts ...grpc.CallOption) (*dbdpb.BounceListenerResponse, error) {
	panic("implement me")
}

func (m *mockDatabaseDaemonProxyClient) ProxyRunDbca(ctx context.Context, in *dbdpb.ProxyRunDbcaRequest, opts ...grpc.CallOption) (*dbdpb.ProxyRunDbcaResponse, error) {
	panic("implement me")
}

func (m *mockDatabaseDaemonProxyClient) ProxyRunNID(ctx context.Context, in *dbdpb.ProxyRunNIDRequest, opts ...grpc.CallOption) (*dbdpb.ProxyRunNIDResponse, error) {
	panic("implement me")
}

func (m *mockDatabaseDaemonProxyClient) ProxyRunInitOracle(ctx context.Context, in *dbdpb.ProxyRunInitOracleRequest, opts ...grpc.CallOption) (*dbdpb.ProxyRunInitOracleResponse, error) {
	panic("implement me")
}

func (m *mockDatabaseDaemonProxyClient) ProxyFetchServiceImageMetaData(ctx context.Context, in *dbdpb.ProxyFetchServiceImageMetaDataRequest, opts ...grpc.CallOption) (*dbdpb.ProxyFetchServiceImageMetaDataResponse, error) {
	return &dbdpb.ProxyFetchServiceImageMetaDataResponse{Version: "12.2", OracleHome: "/u01/app/oracle/product/12.2/db", CdbName: "MYDB"}, nil
}

func (m *mockDatabaseDaemonProxyClient) SetDnfsState(ctx context.Context, in *dbdpb.SetDnfsStateRequest, opts ...grpc.CallOption) (*dbdpb.SetDnfsStateResponse, error) {
	panic("implement me")
}

// Mock osUtil
type mockOsUtil struct {
	commands []string
}

func (m *mockOsUtil) runCommand(bin string, params []string) error {
	m.commands = append(m.commands, bin)
	return nil
}

func (m *mockOsUtil) isReturnCodeEqual(err error, code int) bool {
	panic("implement me")
}

func (m *mockOsUtil) createFile(file string, content io.Reader) error {
	panic("implement me")
}

func (m *mockOsUtil) removeFile(file string) error {
	panic("implement me")
}

func NewMockServer(ctx context.Context, cdbNameFromYaml string) (*Server, error) {

	s := &Server{
		hostName:       "MOCK_HOST",
		database:       &mockDB{},
		osUtil:         &mockOsUtil{},
		databaseSid:    &syncState{},
		dbdClient:      &mockDatabaseDaemonProxyClient{},
		dbdClientClose: nil,
		lroServer:      nil,
		syncJobs:       &syncJobs{},
		gcsUtil:        &util.GCSUtilImpl{},
	}
	s.databaseHome = "DBHOME"
	s.databaseSid.val = "MOCK_DB"
	return s, nil
}

func TestApplyDataPatch(t *testing.T) {
	ctx := context.Background()
	s, err := NewMockServer(ctx, "")
	if err != nil {
		t.Fatalf("error calling New: %v", err)
	}
	_, err = s.applyDataPatch(ctx)
	if err != nil {
		t.Fatalf("error calling applyDataPatch: %v", err)
	}
	if s.dbdClient.(*mockDatabaseDaemonProxyClient).startupCount != 2 {
		t.Fatalf("error, startupCount = %v", s.dbdClient.(*mockDatabaseDaemonProxyClient).startupCount)
	}
	if s.dbdClient.(*mockDatabaseDaemonProxyClient).shutdownCount != 2 {
		t.Fatalf("error, startupCount = %v", s.dbdClient.(*mockDatabaseDaemonProxyClient).startupCount)
	}
	if s.database.(*mockDB).setDatabaseUpgradeModeCount != 1 {
		t.Fatalf("error setDatabaseUpgradeModeCount")
	}
	if s.database.(*mockDB).openPDBsCount != 1 {
		t.Fatalf("error setDatabaseUpgradeModeCount")
	}
	if !reflect.DeepEqual(s.osUtil.(*mockOsUtil).commands, []string{"DBHOME/OPatch/datapatch", "DBHOME/OPatch/datapatch"}) {
		t.Fatalf("error s.osUtil.(*mockOsUtil).commands %v", s.osUtil.(*mockOsUtil).commands)
	}

}

func TestWriteParFile(t *testing.T) {
	dir := t.TempDir()
	okPath := filepath.Join(dir, "ok.par")
	if err := writeParFile(okPath, []string{"SCHEMAS=SCOTT,HR", "DIRECTORY=D"}); err != nil {
		t.Fatalf("writeParFile(valid) unexpected error: %v", err)
	}
	for _, bad := range []string{"SCHEMAS=SCOTT\nFULL=Y", "SCHEMAS=SCOTT\rFULL=Y", "SCHEMAS=SCOTT\x00FULL=Y"} {
		badPath := filepath.Join(dir, "bad.par")
		if err := writeParFile(badPath, []string{bad}); err == nil {
			t.Errorf("writeParFile(%q) succeeded, want error", bad)
		}
		if _, err := os.Stat(badPath); !os.IsNotExist(err) {
			t.Errorf("writeParFile(%q) created file on rejected input", bad)
		}
	}
}

func TestDataPumpExportRejectsParfileInjection(t *testing.T) {
	ctx := context.Background()
	s, err := NewMockServer(ctx, "")
	if err != nil {
		t.Fatalf("NewMockServer() failed: %v", err)
	}
	origNewDB := newDB
	dbOpened := false
	newDB = func(string, string) (oracleDatabase, error) {
		dbOpened = true
		return nil, errors.New("sentinel db open")
	}
	t.Cleanup(func() { newDB = origNewDB })

	cases := []struct {
		name      string
		req       *dbdpb.DataPumpExportRequest
		errSubstr string
	}{
		{"newline in objects", &dbdpb.DataPumpExportRequest{PdbName: "PDB1", ObjectType: "Schemas", Objects: "SCOTT\nFULL=Y"}, "objects"},
		{"unsupported object type", &dbdpb.DataPumpExportRequest{PdbName: "PDB1", ObjectType: "FULL", Objects: "Y"}, "unsupported object type"},
		{"quote in flashbackTime", &dbdpb.DataPumpExportRequest{PdbName: "PDB1", ObjectType: "Schemas", Objects: "SCOTT", FlashbackTime: `SYSTIMESTAMP" FULL=Y`}, "flashback time"},
		{"newline in commandParams", &dbdpb.DataPumpExportRequest{PdbName: "PDB1", ObjectType: "Schemas", Objects: "SCOTT", CommandParams: []string{"METRICS=YES\nFULL=Y"}}, "command parameter"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dbOpened = false
			_, err := s.dataPumpExport(ctx, tc.req)
			if err == nil || !strings.Contains(err.Error(), tc.errSubstr) {
				t.Fatalf("dataPumpExport() err = %v, want substring %q", err, tc.errSubstr)
			}
			if dbOpened {
				t.Errorf("dataPumpExport() reached DB setup for invalid input")
			}
		})
	}

	// Verify valid request passes upfront validation and reaches DB setup.
	dbOpened = false
	_, err = s.dataPumpExport(ctx, &dbdpb.DataPumpExportRequest{PdbName: "PDB1", ObjectType: "Schemas", Objects: "SCOTT,HR"})
	if err == nil || !strings.Contains(err.Error(), "failed to alter user") || !dbOpened {
		t.Fatalf("dataPumpExport(valid) err = %v, dbOpened = %v, want DB setup sentinel", err, dbOpened)
	}
}

func TestResolveDownloadPath(t *testing.T) {
	tests := []struct {
		name, baseDir, gcsPath, dest, want string
		wantErr                            bool
	}{
		{"nested object", "backups/mydb", "backups/mydb/sub/p1.bkp", "/u03/rman", "/u03/rman/sub/p1.bkp", false},
		{"exact single file", "secrets/orapwDB", "secrets/orapwDB", "/u02/orapwDB", "/u02/orapwDB", false},
		{"parent traversal", "backups/mydb", "backups/mydb/../../home/oracle/.bash_profile", "/u03/rman", "", true},
		{"sibling prefix escape", "backups/mydb", "backups/mydb_evil/pwn", "/u03/rman", "", true},
		{"dot segment clobbers dest", "backups/mydb", "backups/mydb/.", "/u03/rman", "", true},
		{"trailing slash", "backups/mydb", "backups/mydb/", "/u03/rman", "", true},
		{"nul byte", "backups/mydb", "backups/mydb/a\x00b", "/u03/rman", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveDownloadPath(tc.baseDir, tc.gcsPath, tc.dest)
			if (err != nil) != tc.wantErr {
				t.Fatalf("resolveDownloadPath() err = %v, wantErr = %v", err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Errorf("resolveDownloadPath() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDownloadDirectoryFromGCSContainment(t *testing.T) {
	const bucket = "test-bucket"
	startFakeGCS := func(t *testing.T, objects map[string]string) (*httptest.Server, *int64) {
		t.Helper()
		var reads int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/storage/v1/b/"+bucket+"/o" {
				prefix := r.URL.Query().Get("prefix")
				var items []map[string]string
				for name := range objects {
					if strings.HasPrefix(name, prefix) {
						items = append(items, map[string]string{"name": name})
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"items": items})
				return
			}
			if strings.HasPrefix(r.URL.Path, "/"+bucket+"/") {
				atomic.AddInt64(&reads, 1)
				if data, ok := objects[strings.TrimPrefix(r.URL.Path, "/"+bucket+"/")]; ok {
					_, _ = io.WriteString(w, data)
					return
				}
			}
			http.NotFound(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv, &reads
	}

	s := &Server{osUtil: &osUtilImpl{}, gcsUtil: &util.GCSUtilImpl{}}

	// Legitimate directory download succeeds.
	srv, reads := startFakeGCS(t, map[string]string{"backups/mydb/sub/p1.bkp": "ok"})
	t.Setenv("STORAGE_EMULATOR_HOST", srv.Listener.Addr().String())
	dest := filepath.Join(t.TempDir(), "rman")
	if _, err := s.DownloadDirectoryFromGCS(context.Background(), &dbdpb.DownloadDirectoryFromGCSRequest{
		GcsPath: "gs://" + bucket + "/backups/mydb", LocalPath: dest,
	}); err != nil {
		t.Fatalf("DownloadDirectoryFromGCS(valid) unexpected error: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "sub/p1.bkp")); err != nil || string(got) != "ok" {
		t.Fatalf("downloaded file = %q, err = %v, want %q", string(got), err, "ok")
	}

	// Traversal object fails before opening GCS object reader or writing outside dest.
	srvBad, badReads := startFakeGCS(t, map[string]string{"backups/mydb/../outside": "pwn"})
	t.Setenv("STORAGE_EMULATOR_HOST", srvBad.Listener.Addr().String())
	base := t.TempDir()
	if _, err := s.DownloadDirectoryFromGCS(context.Background(), &dbdpb.DownloadDirectoryFromGCSRequest{
		GcsPath: "gs://" + bucket + "/backups/mydb", LocalPath: filepath.Join(base, "rman"),
	}); err == nil {
		t.Fatal("DownloadDirectoryFromGCS(traversal) succeeded, want error")
	}
	if atomic.LoadInt64(badReads) != 0 || atomic.LoadInt64(reads) != 1 {
		t.Errorf("unexpected GCS read counts: bad=%d valid=%d", atomic.LoadInt64(badReads), atomic.LoadInt64(reads))
	}
	if _, err := os.Stat(filepath.Join(base, "outside")); !os.IsNotExist(err) {
		t.Fatal("traversal object wrote file outside destination")
	}
}
