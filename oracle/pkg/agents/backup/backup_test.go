package backup

import (
	"context"
	"testing"

	"github.com/google/go-cmp/cmp"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestSectionSize_Zero(t *testing.T) {
	zero := resource.NewQuantity(0, resource.DecimalSI)

	expected := ""
	got := sectionSize(*zero)

	if diff := cmp.Diff(expected, got); diff != "" {
		t.Errorf("Diff: \n%v\n", diff)
	}
}

func TestSectionSize_Bytes(t *testing.T) {
	size := resource.NewQuantity(12, resource.DecimalSI)

	expected := "section size 12"
	got := sectionSize(*size)

	if diff := cmp.Diff(expected, got); diff != "" {
		t.Errorf("Diff: \n%v\n", diff)
	}
}

func TestSectionSize_KBytes(t *testing.T) {
	size := resource.NewQuantity(23_456, resource.DecimalSI)

	expected := "section size 23K"
	got := sectionSize(*size)

	if diff := cmp.Diff(expected, got); diff != "" {
		t.Errorf("Diff: \n%v\n", diff)
	}
}

func TestSectionSize_MBytes(t *testing.T) {
	size := resource.NewQuantity(34_567_890, resource.DecimalSI)

	expected := "section size 34M"
	got := sectionSize(*size)

	if diff := cmp.Diff(expected, got); diff != "" {
		t.Errorf("Diff: \n%v\n", diff)
	}
}

func TestSectionSize_GBytes(t *testing.T) {
	size := resource.NewQuantity(45_678_901_234, resource.DecimalSI)

	expected := "section size 45G"
	got := sectionSize(*size)

	if diff := cmp.Diff(expected, got); diff != "" {
		t.Errorf("Diff: \n%v\n", diff)
	}
}

func TestValidateBackupTag(t *testing.T) {
	ctx := context.Background()
	for _, valid := range []string{"20260703120000", "TAG_1", "A12345678901234567890123456789"} {
		if err := ValidateBackupTag(valid); err != nil {
			t.Errorf("ValidateBackupTag(%q) unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "x'; host 'id'; delete noprompt backup tag='x", "tag\nhost id", "tag with space", "A123456789012345678901234567890"} {
		if err := ValidateBackupTag(invalid); err == nil {
			t.Errorf("ValidateBackupTag(%q) succeeded, want error", invalid)
		}
		if err := PhysicalBackupDelete(ctx, &Params{BackupTag: invalid}); err == nil {
			t.Errorf("PhysicalBackupDelete(%q) succeeded, want error", invalid)
		}
		if invalid != "" {
			if _, err := PhysicalBackup(ctx, &Params{BackupTag: invalid}); err == nil {
				t.Errorf("PhysicalBackup(%q) succeeded, want error", invalid)
			}
		}
	}
	if _, err := PhysicalBackup(ctx, nil); err == nil {
		t.Error("PhysicalBackup(nil) succeeded, want error")
	}
	if err := PhysicalBackupDelete(ctx, nil); err == nil {
		t.Error("PhysicalBackupDelete(nil) succeeded, want error")
	}
}
