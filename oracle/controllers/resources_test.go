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

package controllers

import (
	"io/ioutil"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	commonv1alpha1 "github.com/GoogleCloudPlatform/elcarro-oracle-operator/common/api/v1alpha1"
	"github.com/GoogleCloudPlatform/elcarro-oracle-operator/oracle/api/v1alpha1"
	"github.com/GoogleCloudPlatform/elcarro-oracle-operator/oracle/pkg/agents/consts"
)

func TestBuildPVCMounts(t *testing.T) {

	testCases := []struct {
		Name         string
		InstanceName string
		DiskSpec     []commonv1alpha1.DiskSpec
		wantMounts   []corev1.VolumeMount
	}{
		{
			Name:         "default - data and log disk only",
			InstanceName: "myinst",
			DiskSpec: []commonv1alpha1.DiskSpec{
				{Name: "DataDisk"},
				{Name: "LogDisk"},
			},
			wantMounts: []corev1.VolumeMount{
				{
					Name:      "myinst-pvc-u02",
					MountPath: "/u02",
				},
				{
					Name:      "myinst-pvc-u03",
					MountPath: "/u03",
				},
			},
		},
		{
			Name:         "default - data, log and backup",
			InstanceName: "myinst",
			DiskSpec: []commonv1alpha1.DiskSpec{
				{Name: "DataDisk"},
				{Name: "LogDisk"},
				{Name: "BackupDisk"},
			},
			wantMounts: []corev1.VolumeMount{
				{
					Name:      "myinst-pvc-u02",
					MountPath: "/u02",
				},
				{
					Name:      "myinst-pvc-u03",
					MountPath: "/u03",
				},
				{
					Name:      "myinst-pvc-u04",
					MountPath: "/u04",
				},
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.Name, func(t *testing.T) {
			sp := StsParams{
				Disks: tc.DiskSpec,
				Inst: &v1alpha1.Instance{
					ObjectMeta: metav1.ObjectMeta{
						Name: tc.InstanceName,
					},
				},
			}

			gotVolumeMounts := buildPVCMounts(sp)

			if len(gotVolumeMounts) != len(tc.wantMounts) {
				t.Errorf("got len(volumeMounts)=%d, want %d", len(gotVolumeMounts), len(tc.wantMounts))
			}

			for _, wantMount := range tc.wantMounts {
				var gotMount corev1.VolumeMount
				for _, mount := range gotVolumeMounts {
					if mount.Name == wantMount.Name {
						gotMount = mount
						break
					}
				}
				if gotMount.MountPath != wantMount.MountPath {
					t.Errorf("got mountPath=%s, want %s", gotMount.MountPath, wantMount.MountPath)
				}
			}
		})
	}
}

func writeString(t *testing.T, path, filename string, lines ...string) func() {
	t.Helper()
	content := strings.Join(lines, "\n")
	p := filepath.Join(path, filename)
	return func() {
		if err := ioutil.WriteFile(
			p,
			[]byte(content),
			0600,
		); err != nil {
			t.Fatalf("error while creating a test file at [%v] content [%v]: %v", p, content, err)
		}
		t.Logf("Written content [%v] to file [%v]\n", content, p)
	}
}

func TestRequestMemoryInMi(t *testing.T) {
	testDir, err := ioutil.TempDir("", "TestMemory")
	if err != nil {
		t.Fatalf("failed to create test dir: %v", err)
	}
	podInfoDirBackup := podInfoDir
	defer func() {
		podInfoDir = podInfoDirBackup
	}()
	podInfoDir = filepath.Join(testDir)
	defer os.RemoveAll(testDir)

	tests := []struct {
		name    string
		setup   func()
		want    int
		wantErr bool
	}{
		{
			name:    "no file return error",
			setup:   func() {},
			want:    0,
			wantErr: true,
		},
		{
			name:    "file content not int return error",
			setup:   writeString(t, testDir, podInfoMemRequestSubPath, "1.35"),
			want:    0,
			wantErr: true,
		},
		{
			name:    "happy case return string",
			setup:   writeString(t, testDir, podInfoMemRequestSubPath, "42"),
			want:    42,
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup()
			got, err := RequestedMemoryInMi()
			if (err != nil) != tt.wantErr {
				t.Errorf("RequestMemoryInMi() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("RequestMemoryInMi() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNewDBDaemonTLSSecrets(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() failed: %v", err)
	}
	inst := &v1alpha1.Instance{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "mydb",
			Namespace: "db",
			UID:       "uid-1234",
		},
	}

	serverSecret, clientSecret, err := NewDBDaemonTLSSecrets(inst, scheme)
	if err != nil {
		t.Fatalf("NewDBDaemonTLSSecrets() failed: %v", err)
	}
	if serverSecret.Name != "mydb-dbdaemon-server-tls" || clientSecret.Name != "mydb-dbdaemon-client-tls" {
		t.Errorf("unexpected secret names: server=%q client=%q", serverSecret.Name, clientSecret.Name)
	}
	for _, k := range []string{consts.DBDaemonCACertKey, consts.DBDaemonServerCertKey, consts.DBDaemonServerKeyKey} {
		if len(serverSecret.Data[k]) == 0 {
			t.Errorf("serverSecret missing key %q", k)
		}
	}
	if _, hasClientKey := serverSecret.Data[consts.DBDaemonClientKeyKey]; hasClientKey {
		t.Error("serverSecret unexpectedly contains client private key")
	}
	for _, k := range []string{consts.DBDaemonCACertKey, consts.DBDaemonClientCertKey, consts.DBDaemonClientKeyKey} {
		if len(clientSecret.Data[k]) == 0 {
			t.Errorf("clientSecret missing key %q", k)
		}
	}
	if _, hasServerKey := clientSecret.Data[consts.DBDaemonServerKeyKey]; hasServerKey {
		t.Error("clientSecret unexpectedly contains server private key")
	}
	if len(serverSecret.OwnerReferences) != 1 || len(clientSecret.OwnerReferences) != 1 {
		t.Errorf("expected owner references on both secrets: server=%d client=%d", len(serverSecret.OwnerReferences), len(clientSecret.OwnerReferences))
	}
}

func TestNewDBDaemonNetworkPolicy(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() failed: %v", err)
	}
	inst := &v1alpha1.Instance{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "mydb",
			Namespace: "db",
			UID:       "uid-1234",
		},
	}

	netPol, err := NewDBDaemonNetworkPolicy(inst, scheme)
	if err != nil {
		t.Fatalf("NewDBDaemonNetworkPolicy() failed: %v", err)
	}
	if netPol.Name != "mydb-dbdaemon-netpol" || netPol.Namespace != "db" {
		t.Errorf("unexpected NetworkPolicy name/ns: %s/%s", netPol.Namespace, netPol.Name)
	}
	if netPol.Spec.PodSelector.MatchLabels["instance"] != "mydb" ||
		netPol.Spec.PodSelector.MatchLabels["task-type"] != DatabaseTaskType {
		t.Errorf("unexpected PodSelector: %+v", netPol.Spec.PodSelector)
	}
	if len(netPol.Spec.PolicyTypes) != 1 || netPol.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress {
		t.Errorf("unexpected PolicyTypes: %+v", netPol.Spec.PolicyTypes)
	}
	if len(netPol.Spec.Ingress) != 2 {
		t.Fatalf("expected 2 ingress rules (dbdaemon + oracle listeners), got %d", len(netPol.Spec.Ingress))
	}
	dbRule := netPol.Spec.Ingress[0]
	if len(dbRule.Ports) != 1 || dbRule.Ports[0].Port.IntVal != consts.DefaultDBDaemonPort {
		t.Errorf("dbdaemon rule ports = %+v, want port %d", dbRule.Ports, consts.DefaultDBDaemonPort)
	}
	if len(dbRule.From) != 2 {
		t.Fatalf("dbdaemon rule From count = %d, want 2 (operator + pitr)", len(dbRule.From))
	}
	if dbRule.From[0].NamespaceSelector == nil || dbRule.From[0].PodSelector == nil ||
		dbRule.From[0].NamespaceSelector.MatchLabels["control-plane"] != "controller-manager" ||
		dbRule.From[0].PodSelector.MatchLabels["control-plane"] != "controller-manager" {
		t.Errorf("unexpected operator peer selector: %+v", dbRule.From[0])
	}
	if dbRule.From[1].PodSelector == nil || dbRule.From[1].PodSelector.MatchLabels[PITRInstanceLabel] != "mydb" {
		t.Errorf("unexpected PITR peer selector: %+v", dbRule.From[1])
	}
	listenerRule := netPol.Spec.Ingress[1]
	if len(listenerRule.From) != 0 || len(listenerRule.Ports) != 2 {
		t.Errorf("unexpected Oracle listener rule: %+v", listenerRule)
	}
}

func TestNewPodTemplateMountsDBDaemonTLS(t *testing.T) {
	inst := v1alpha1.Instance{
		ObjectMeta: metav1.ObjectMeta{Name: "mydb", Namespace: "db"},
	}
	sp := StsParams{
		Inst:      &inst,
		Namespace: "db",
		StsName:   "mydb-sts",
		Images: map[string]string{
			"service":         "svc-img",
			"dbinit":          "init-img",
			"logging_sidecar": "log-img",
		},
		ConfigMap: &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "mydb-cm"}},
		Disks:     defaultDisks,
		Log:       logr.Discard(),
	}

	tmpl := NewPodTemplate(sp, inst)
	wantVolByContainer := map[string]string{
		"oracledb":             dbdaemonClientTLSVolume,
		"dbdaemon":             dbdaemonServerTLSVolume,
		"alert-log-sidecar":    dbdaemonClientTLSVolume,
		"listener-log-sidecar": dbdaemonClientTLSVolume,
	}
	for _, c := range tmpl.Spec.Containers {
		wantVol, ok := wantVolByContainer[c.Name]
		if !ok {
			continue
		}
		found := false
		for _, m := range c.VolumeMounts {
			if m.MountPath == consts.DBDaemonTLSDir {
				found = true
				if m.Name != wantVol || !m.ReadOnly {
					t.Errorf("container %s TLS mount = %+v, want volume %q ReadOnly=true", c.Name, m, wantVol)
				}
			}
		}
		if !found {
			t.Errorf("container %s missing mount at %s", c.Name, consts.DBDaemonTLSDir)
		}
	}
}
