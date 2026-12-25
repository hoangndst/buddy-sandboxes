package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// TenantPolicySpec defines inline ResourceQuota and LimitRange defaults for a tenant namespace.
type TenantPolicySpec struct {
	ResourceQuota   map[string]string `json:"resourceQuota"`
	DefaultRequests map[string]string `json:"defaultRequests"`
	DefaultLimits   map[string]string `json:"defaultLimits"`
}

// TenantSpec binds a tenant namespace to one admitted account or organization.
// +kubebuilder:validation:XValidation:rule="self.operationID == oldSelf.operationID && self.userID == oldSelf.userID && self.kind == oldSelf.kind",message="tenant identity bindings are immutable"
type TenantSpec struct {
	// +kubebuilder:validation:Enum=personal;org
	// +kubebuilder:default=personal
	// +optional
	Kind string `json:"kind,omitempty"`
	// +kubebuilder:validation:Pattern="^op_[a-z2-7]{26}$"
	OperationID string `json:"operationID"`
	// +kubebuilder:validation:Pattern="^[A-Za-z0-9_-]{16,64}$"
	UserID string `json:"userID"`
	// +kubebuilder:validation:Pattern="^[a-zA-Z0-9]([-_.a-zA-Z0-9]{0,61}[a-zA-Z0-9])?$"
	PolicyVersion string `json:"policyVersion"`
	// +kubebuilder:validation:Pattern="^[0-9a-f]{64}$"
	PolicyDigest string `json:"policyDigest"`
	// +kubebuilder:validation:Pattern="^[0-9a-f]{64}$"
	Proof string `json:"proof"`
	// +optional
	Policy *TenantPolicySpec `json:"policy,omitempty"`
}

type TenantStatus struct {
	NamespaceUID string       `json:"namespaceUID,omitempty"`
	VerifiedAt   *metav1.Time `json:"verifiedAt,omitempty"`
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^buddy-[a-z2-7]{26}$')",message="expected a generated personal namespace name"
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=".status.conditions[?(@.type=='Ready')].status"

// Tenant lives in the installation namespace. Its name is the assigned namespace.
type Tenant struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              TenantSpec   `json:"spec"`
	Status            TenantStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type TenantList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Tenant `json:"items"`
}

func init() { SchemeBuilder.Register(&Tenant{}, &TenantList{}) }
