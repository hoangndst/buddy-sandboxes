// Package tenancy contains the admission rules required by the tenant controller.
package tenancy

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"io"
	"reflect"

	admission "k8s.io/api/admissionregistration/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

//go:embed admission.yaml
var manifests []byte

func Check(ctx context.Context, reader client.Reader) error {
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(manifests), 4096)
	for {
		var want admission.ValidatingAdmissionPolicy
		if err := decoder.Decode(&want); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		var binding admission.ValidatingAdmissionPolicyBinding
		if err := decoder.Decode(&binding); err != nil {
			return err
		}
		var got admission.ValidatingAdmissionPolicy
		var active admission.ValidatingAdmissionPolicyBinding
		if err := reader.Get(ctx, client.ObjectKeyFromObject(&want), &got); err != nil {
			return err
		}
		if err := reader.Get(ctx, client.ObjectKeyFromObject(&binding), &active); err != nil {
			return err
		}
		if got.DeletionTimestamp != nil || active.DeletionTimestamp != nil ||
			got.Status.ObservedGeneration != got.Generation ||
			!reflect.DeepEqual(got.Spec, want.Spec) || !reflect.DeepEqual(active.Spec, binding.Spec) {
			return fmt.Errorf("required tenant admission policy %q is not enforced", want.Name)
		}
	}
}
