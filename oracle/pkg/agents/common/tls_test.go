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

package common

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/GoogleCloudPlatform/elcarro-oracle-operator/oracle/pkg/agents/consts"
)

func TestDBDaemonMTLSEnforcement(t *testing.T) {
	bundle, err := GenerateDBDaemonTLSBundle("mydb-dbdaemon-svc", "db")
	if err != nil {
		t.Fatalf("GenerateDBDaemonTLSBundle() failed: %v", err)
	}
	otherBundle, err := GenerateDBDaemonTLSBundle("other-dbdaemon-svc", "db")
	if err != nil {
		t.Fatalf("GenerateDBDaemonTLSBundle(other) failed: %v", err)
	}

	serverCreds, err := NewServerMTLSCredentials(bundle.CACertPEM, bundle.ServerCertPEM, bundle.ServerKeyPEM)
	if err != nil {
		t.Fatalf("NewServerMTLSCredentials() failed: %v", err)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() failed: %v", err)
	}
	defer lis.Close()

	srv := grpc.NewServer(grpc.Creds(serverCreds))
	go srv.Serve(lis)
	defer srv.Stop()

	// Valid mTLS client with service DNS name succeeds.
	t.Run("valid mTLS with service serverName succeeds", func(t *testing.T) {
		creds, err := NewClientMTLSCredentials(bundle.CACertPEM, bundle.ClientCertPEM, bundle.ClientKeyPEM, "mydb-dbdaemon-svc")
		if err != nil {
			t.Fatalf("NewClientMTLSCredentials() failed: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		conn, err := DatabaseDaemonDialService(ctx, lis.Addr().String(), creds, grpc.WithBlock())
		if err != nil {
			t.Fatalf("DatabaseDaemonDialService(valid) failed: %v", err)
		}
		conn.Close()
	})

	// Valid mTLS client with localhost serverName succeeds (same-pod callers).
	t.Run("valid mTLS with localhost serverName succeeds", func(t *testing.T) {
		creds, err := NewClientMTLSCredentials(bundle.CACertPEM, bundle.ClientCertPEM, bundle.ClientKeyPEM, consts.Localhost)
		if err != nil {
			t.Fatalf("NewClientMTLSCredentials(localhost) failed: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		conn, err := DatabaseDaemonDialService(ctx, lis.Addr().String(), creds, grpc.WithBlock())
		if err != nil {
			t.Fatalf("DatabaseDaemonDialService(localhost) failed: %v", err)
		}
		conn.Close()
	})

	// Plaintext unauthenticated client is rejected.
	t.Run("plaintext client rejected", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		conn, err := grpc.DialContext(ctx, lis.Addr().String(),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithBlock(),
			grpc.FailOnNonTempDialError(true),
		)
		if err == nil {
			conn.Close()
			t.Fatal("plaintext dial succeeded against mTLS dbdaemon server, want failure")
		}
	})

	// One-way TLS client without a client certificate is rejected.
	t.Run("client without certificate rejected", func(t *testing.T) {
		caPool := x509.NewCertPool()
		caPool.AppendCertsFromPEM(bundle.CACertPEM)
		oneWayCreds := credentials.NewTLS(&tls.Config{
			MinVersion: tls.VersionTLS12,
			RootCAs:    caPool,
			ServerName: "mydb-dbdaemon-svc",
		})
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		conn, err := DatabaseDaemonDialService(ctx, lis.Addr().String(), oneWayCreds,
			grpc.WithBlock(),
			grpc.FailOnNonTempDialError(true),
		)
		if err == nil {
			conn.Close()
			t.Fatal("one-way TLS dial without client cert succeeded, want failure")
		}
	})

	// Client presenting certificate from another instance CA is rejected.
	t.Run("client cert from different instance CA rejected", func(t *testing.T) {
		creds, err := NewClientMTLSCredentials(bundle.CACertPEM, otherBundle.ClientCertPEM, otherBundle.ClientKeyPEM, "mydb-dbdaemon-svc")
		if err != nil {
			t.Fatalf("NewClientMTLSCredentials() failed: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		conn, err := DatabaseDaemonDialService(ctx, lis.Addr().String(), creds,
			grpc.WithBlock(),
			grpc.FailOnNonTempDialError(true),
		)
		if err == nil {
			conn.Close()
			t.Fatal("mTLS dial with untrusted client cert succeeded, want failure")
		}
	})

	// Client expecting wrong serverName is rejected.
	t.Run("mismatched serverName rejected", func(t *testing.T) {
		creds, err := NewClientMTLSCredentials(bundle.CACertPEM, bundle.ClientCertPEM, bundle.ClientKeyPEM, "wrong-svc")
		if err != nil {
			t.Fatalf("NewClientMTLSCredentials() failed: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		conn, err := DatabaseDaemonDialService(ctx, lis.Addr().String(), creds,
			grpc.WithBlock(),
			grpc.FailOnNonTempDialError(true),
		)
		if err == nil {
			conn.Close()
			t.Fatal("mTLS dial with mismatched serverName succeeded, want failure")
		}
	})
}

func TestLoadMTLSCredentialsFromDiskAndFailClosed(t *testing.T) {
	bundle, err := GenerateDBDaemonTLSBundle("inst-dbdaemon-svc", "ns")
	if err != nil {
		t.Fatalf("GenerateDBDaemonTLSBundle() failed: %v", err)
	}

	serverDir := t.TempDir()
	clientDir := t.TempDir()
	writeFile := func(dir, name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatalf("WriteFile(%s/%s) failed: %v", dir, name, err)
		}
	}
	writeFile(serverDir, consts.DBDaemonCACertKey, bundle.CACertPEM)
	writeFile(serverDir, consts.DBDaemonServerCertKey, bundle.ServerCertPEM)
	writeFile(serverDir, consts.DBDaemonServerKeyKey, bundle.ServerKeyPEM)

	writeFile(clientDir, consts.DBDaemonCACertKey, bundle.CACertPEM)
	writeFile(clientDir, consts.DBDaemonClientCertKey, bundle.ClientCertPEM)
	writeFile(clientDir, consts.DBDaemonClientKeyKey, bundle.ClientKeyPEM)

	if _, err := LoadServerMTLSCredentials(serverDir); err != nil {
		t.Fatalf("LoadServerMTLSCredentials(valid) failed: %v", err)
	}
	if _, err := LoadClientMTLSCredentials(clientDir, "inst-dbdaemon-svc"); err != nil {
		t.Fatalf("LoadClientMTLSCredentials(valid) failed: %v", err)
	}

	// Fail closed on missing/empty directories or nil credentials.
	if _, err := LoadServerMTLSCredentials(""); err == nil {
		t.Error("LoadServerMTLSCredentials(\"\") succeeded, want error")
	}
	if _, err := LoadServerMTLSCredentials(t.TempDir()); err == nil {
		t.Error("LoadServerMTLSCredentials(empty dir) succeeded, want error")
	}
	if _, err := LoadClientMTLSCredentials(clientDir, ""); err == nil {
		t.Error("LoadClientMTLSCredentials(empty serverName) succeeded, want error")
	}
	if _, err := DatabaseDaemonDialService(context.Background(), "127.0.0.1:3203", nil); err == nil {
		t.Error("DatabaseDaemonDialService(nil creds) succeeded, want error")
	}
}
