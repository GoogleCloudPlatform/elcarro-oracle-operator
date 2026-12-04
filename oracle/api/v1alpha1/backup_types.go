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

package v1alpha1

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	commonv1alpha1 "github.com/GoogleCloudPlatform/elcarro-oracle-operator/common/api/v1alpha1"
)

// This is the contract. This Backup is Anthos DB Operator compliant.
var _ commonv1alpha1.Backup = &Backup{}

// BackpSpec defines the common specifications for a Backup.
func (i *Backup) BackupSpec() *commonv1alpha1.BackupSpec {
	return &i.Spec.BackupSpec
}

// BackupScheduleStatus defines the common status for a BackupSchedule.
func (i *Backup) BackupStatus() *commonv1alpha1.BackupStatus {
	return &i.Status.BackupStatus
}

// BackupSpec defines the desired state of Backup.
type BackupSpec struct {
	// Backup specs that are common across all database engines.
	commonv1alpha1.BackupSpec `json:",inline"`

	// Mode specifies how this backup will be managed by the operator.
	// if it is not set, the operator tries to create a backup based on the specifications.
	// if it is set to VerifyExists, the operator verifies the existence of a backup.
	// +optional
	// +kubebuilder:validation:Enum=VerifyExists
	Mode BackupMode `json:"mode,omitempty"`

	// Backup sub-type, which is only relevant for a Physical backup type
	// (e.g. RMAN). If omitted, the default of Instance(Level) is assumed.
	// Supported options at this point are: Instance or Database level backups.
	// +kubebuilder:validation:Enum=Instance;Database;Tablespace;Datafile
	// +optional
	Subtype string `json:"subType,omitempty"`

	// VolumeSnapshotClass points to a particular CSI driver and is used
	// for taking a volume snapshot. If requested here at the Backup
	// level, this setting overrides the platform default as well
	// as the default set via the Config (global user preferences).
	VolumeSnapshotClass string `json:"volumeSnapshotClass,omitempty"`

	// For a Physical backup this slice can be used to indicate what
	// PDBs, schemas, tablespaces or tables to back up.
	// +optional
	BackupItems []string `json:"backupItems,omitempty"`

	// For a Physical backup the choices are Backupset and Image Copies.
	// Backupset is the default, but if Image Copies are required,
	// flip this flag to false.
	// +optional
	Backupset *bool `json:"backupset,omitempty"`

	// For a Physical backup, optionally turn on compression,
	// by flipping this flag to true. The default is false.
	Compressed bool `json:"compressed,omitempty"`

	// For a Physical backup, optionally turn on an additional "check
	// logical" option. The default is off.
	// +optional
	CheckLogical bool `json:"checkLogical,omitempty"`

	// For a Physical backup, optionally indicate a degree of parallelism
	// also known as DOP.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	Dop int32 `json:"dop,omitempty"`

	// For a Physical backup, optionally specify an incremental level.
	// The default is 0 (the whole database).
	// +optional
	Level int32 `json:"level,omitempty"`

	// For a Physical backup, optionally specify filesperset.
	// The default depends on a type of backup, generally 64.
	// +optional
	Filesperset int32 `json:"filesperset,omitempty"`

	// For a Physical backup, optionally specify a section size in various
	// units (K M G).
	// +optional
	SectionSize resource.Quantity `json:"sectionSize,omitempty"`

	// For a Physical backup, optionally specify the time threshold.
	// If a threshold is reached, the backup request would time out and
	// error out. The threshold is expressed in minutes.
	// Don't include the unit (minutes), just the integer.
	// +optional
	TimeLimitMinutes int32 `json:"timeLimitMinutes,omitempty"`

	// For a Physical backup, optionally specify a local backup dir.
	// If omitted, /u03/app/oracle/rman is assumed.
	// +optional
	LocalPath string `json:"localPath,omitempty"`

	// If set up ahead of time, the backup sets of a physical backup can be
	// optionally transferred to a GCS bucket.
	// A user is to ensure proper write access to the bucket from within the
	// Oracle Operator.
	// +optional
	// +kubebuilder:validation:Pattern=`^gs:\/\/.+$`
	GcsPath string `json:"gcsPath,omitempty"`

	// Similar to GcsPath but specify a Gcs directory.
	// The backup sets of physical backup will be transferred to this GcsDir under a folder named .backup.Spec.Name.
	// This field is usually set in .backupSchedule.Spec.backSpec to specify a GcsDir which all scheduled backups will be uploaded to.
	// A user is to ensure proper write access to the bucket from within the
	// Oracle Operator.
	// +optional
	// +kubebuilder:validation:Pattern=`^gs:\/\/.+$`
	GcsDir string `json:"gcsDir,omitempty"`
}

// BackupMode describes how a backup be managed by the operator.
type BackupMode string

const (
	// VerifyExists means the operator will verify the existence of a backup
	// instead of creating a new backup.
	VerifyExists BackupMode = "VerifyExists"
)

// BackupStatus defines the observed state of Backup.
type BackupStatus struct {
	// Backup status that is common across all database engines.
	commonv1alpha1.BackupStatus `json:",inline"`
	GcsPath                     string `json:"gcsPath,omitempty"`
	BackupID                    string `json:"backupid,omitempty"`
	// BackupTime is used as an RMAN backup tag (YYYYMMDDHHMMSS).
	// +kubebuilder:validation:Pattern="^[0-9]{14}$"
	BackupTime string `json:"backuptime,omitempty"`
	// +optional
	StartTime *metav1.Time `json:"startTime,omitempty"`
	// +optional
	Duration *metav1.Duration `json:"duration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:JSONPath=".spec.instance",name="Instance Name",type="string"
// +kubebuilder:printcolumn:JSONPath=".spec.type",name="Backup Type",type="string"
// +kubebuilder:printcolumn:JSONPath=".spec.subType",name="Backup SubType",type="string"
// +kubebuilder:printcolumn:JSONPath=".spec.dop",name="DOP",type="integer"
// +kubebuilder:printcolumn:JSONPath=".spec.backupset",name="BS/IC",type="boolean"
// +kubebuilder:printcolumn:JSONPath=".spec.gcsPath",name="GCS Path",type="string"
// +kubebuilder:printcolumn:JSONPath=".status.phase",name="Phase",type="string"
// +kubebuilder:printcolumn:JSONPath=".status.backupid",name="Backup ID",type="string"
// +kubebuilder:printcolumn:JSONPath=".status.backuptime",name="Backup Time",type="string"
// +kubebuilder:printcolumn:JSONPath=".status.startTime",name="Start Time",type="string"
// +kubebuilder:printcolumn:JSONPath=".status.duration",name="Duration",type="string"
// +kubebuilder:printcolumn:JSONPath=`.status.conditions[?(@.type=="Ready")].status`,name="ReadyStatus",type="string",priority=1
// +kubebuilder:printcolumn:JSONPath=`.status.conditions[?(@.type=="Ready")].reason`,name="ReadyReason",type="string",priority=1
// +kubebuilder:printcolumn:JSONPath=`.status.conditions[?(@.type=="Ready")].message`,name="ReadyMessage",type="string",priority=1

// Backup is the Schema for the backups API.
type Backup struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   BackupSpec   `json:"spec,omitempty"`
	Status BackupStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// BackupList contains a list of Backup.
type BackupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Backup `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Backup{}, &BackupList{})
}

func (backup *Backup) SectionSize() int32 {
	sectionSize64, ok := backup.Spec.SectionSize.AsInt64()
	if !ok {
		sectionSize64 = backup.Spec.SectionSize.AsDec().UnscaledBig().Int64()
	}
	sectionSize32 := int32(sectionSize64)

	return sectionSize32
}
