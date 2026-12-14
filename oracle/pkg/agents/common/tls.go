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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"google.golang.org/grpc/credentials"

	"github.com/GoogleCloudPlatform/elcarro-oracle-operator/oracle/pkg/agents/consts"
)

const dbdaemonCertValidity = 10 * 365 * 24 * time.Hour

// DBDaemonTLSBundle holds PEM-encoded mTLS certificates and keys for a single
// dbdaemon instance. The CA private key is intentionally omitted so workloads
// mounting the server or client Secrets cannot mint additional certificates.
type DBDaemonTLSBundle struct {
	CACertPEM     []byte
	ServerCertPEM []byte
	ServerKeyPEM  []byte
	ClientCertPEM []byte
	ClientKeyPEM  []byte
}

// DefaultDBDaemonTLSDir returns the configured directory for dbdaemon mTLS files.
func DefaultDBDaemonTLSDir() string {
	if dir := os.Getenv(consts.DBDaemonTLSDirEnv); dir != "" {
		return dir
	}
	return consts.DBDaemonTLSDir
}

// GenerateDBDaemonTLSBundle generates an ephemeral per-instance CA and signs
// dedicated server and client leaf certificates for dbdaemon mTLS.
func GenerateDBDaemonTLSBundle(serviceName, namespace string) (*DBDaemonTLSBundle, error) {
	if serviceName == "" {
		return nil, fmt.Errorf("dbdaemon TLS serviceName must not be empty")
	}

	now := time.Now().UTC()
	notBefore := now.Add(-5 * time.Minute)
	notAfter := now.Add(dbdaemonCertValidity)

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("failed to generate dbdaemon CA key: %w", err)
	}
	caSerial, err := newSerialNumber()
	if err != nil {
		return nil, err
	}
	caTmpl := &x509.Certificate{
		SerialNumber: caSerial,
		Subject: pkix.Name{
			CommonName: fmt.Sprintf("%s-ca", serviceName),
		},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create dbdaemon CA cert: %w", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, fmt.Errorf("failed to parse dbdaemon CA cert: %w", err)
	}

	dnsNames := []string{serviceName, consts.Localhost}
	if namespace != "" {
		dnsNames = append(dnsNames,
			fmt.Sprintf("%s.%s.svc", serviceName, namespace),
			fmt.Sprintf("%s.%s.svc.cluster.local", serviceName, namespace),
		)
	}

	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("failed to generate dbdaemon server key: %w", err)
	}
	serverSerial, err := newSerialNumber()
	if err != nil {
		return nil, err
	}
	serverTmpl := &x509.Certificate{
		SerialNumber: serverSerial,
		Subject: pkix.Name{
			CommonName: serviceName,
		},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              dnsNames,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTmpl, caCert, &serverKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create dbdaemon server cert: %w", err)
	}

	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("failed to generate dbdaemon client key: %w", err)
	}
	clientSerial, err := newSerialNumber()
	if err != nil {
		return nil, err
	}
	clientTmpl := &x509.Certificate{
		SerialNumber: clientSerial,
		Subject: pkix.Name{
			CommonName: fmt.Sprintf("%s-client", serviceName),
		},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTmpl, caCert, &clientKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create dbdaemon client cert: %w", err)
	}

	serverKeyPEM, err := marshalECKeyPEM(serverKey)
	if err != nil {
		return nil, err
	}
	clientKeyPEM, err := marshalECKeyPEM(clientKey)
	if err != nil {
		return nil, err
	}

	return &DBDaemonTLSBundle{
		CACertPEM:     pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		ServerCertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER}),
		ServerKeyPEM:  serverKeyPEM,
		ClientCertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER}),
		ClientKeyPEM:  clientKeyPEM,
	}, nil
}

// NewServerMTLSCredentials builds gRPC server TransportCredentials enforcing
// TLS >= 1.2 and verified client certificates signed by caPEM.
func NewServerMTLSCredentials(caPEM, certPEM, keyPEM []byte) (credentials.TransportCredentials, error) {
	caPool, err := parseCAPool(caPEM)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("failed to load dbdaemon server certificate: %w", err)
	}
	return credentials.NewTLS(&tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		ClientCAs:    caPool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}), nil
}

// LoadServerMTLSCredentials loads dbdaemon server mTLS credentials from tlsDir.
func LoadServerMTLSCredentials(tlsDir string) (credentials.TransportCredentials, error) {
	if tlsDir == "" {
		return nil, fmt.Errorf("dbdaemon server TLS directory must not be empty")
	}
	caPEM, err := os.ReadFile(filepath.Join(tlsDir, consts.DBDaemonCACertKey))
	if err != nil {
		return nil, fmt.Errorf("failed to read dbdaemon CA cert: %w", err)
	}
	certPEM, err := os.ReadFile(filepath.Join(tlsDir, consts.DBDaemonServerCertKey))
	if err != nil {
		return nil, fmt.Errorf("failed to read dbdaemon server cert: %w", err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(tlsDir, consts.DBDaemonServerKeyKey))
	if err != nil {
		return nil, fmt.Errorf("failed to read dbdaemon server key: %w", err)
	}
	return NewServerMTLSCredentials(caPEM, certPEM, keyPEM)
}

// NewClientMTLSCredentials builds gRPC client TransportCredentials enforcing
// TLS >= 1.2 with mutual authentication and server identity verification.
func NewClientMTLSCredentials(caPEM, certPEM, keyPEM []byte, serverName string) (credentials.TransportCredentials, error) {
	if serverName == "" {
		return nil, fmt.Errorf("dbdaemon client TLS serverName must not be empty")
	}
	caPool, err := parseCAPool(caPEM)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("failed to load dbdaemon client certificate: %w", err)
	}
	return credentials.NewTLS(&tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		RootCAs:      caPool,
		ServerName:   serverName,
	}), nil
}

// LoadClientMTLSCredentials loads dbdaemon client mTLS credentials from tlsDir.
func LoadClientMTLSCredentials(tlsDir, serverName string) (credentials.TransportCredentials, error) {
	if tlsDir == "" {
		return nil, fmt.Errorf("dbdaemon client TLS directory must not be empty")
	}
	caPEM, err := os.ReadFile(filepath.Join(tlsDir, consts.DBDaemonCACertKey))
	if err != nil {
		return nil, fmt.Errorf("failed to read dbdaemon CA cert: %w", err)
	}
	certPEM, err := os.ReadFile(filepath.Join(tlsDir, consts.DBDaemonClientCertKey))
	if err != nil {
		return nil, fmt.Errorf("failed to read dbdaemon client cert: %w", err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(tlsDir, consts.DBDaemonClientKeyKey))
	if err != nil {
		return nil, fmt.Errorf("failed to read dbdaemon client key: %w", err)
	}
	return NewClientMTLSCredentials(caPEM, certPEM, keyPEM, serverName)
}

func parseCAPool(caPEM []byte) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("failed to parse dbdaemon CA certificate PEM")
	}
	return pool, nil
}

func newSerialNumber() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to generate certificate serial number: %w", err)
	}
	return n, nil
}

func marshalECKeyPEM(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal EC private key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), nil
}
