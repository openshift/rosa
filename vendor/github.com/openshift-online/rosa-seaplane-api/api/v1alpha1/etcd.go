package v1alpha1

// EtcdSpec is a Seaplane-owned mirror of hypershiftv1beta1.EtcdSpec that
// exposes only the managed-etcd backup encryption configuration.
// managementType, storage, scheduling, shards, and unmanaged are
// platform-owned: the operator defaults them at render time, and update
// requests merge raw JSON into the internal spec, so they must stay
// service-set to be rejected by the field validator. Their mirror types are
// deliberately incompatible with the internal JSON shapes so the projection
// roundtrip structurally drops any stored value (the trustedCA precedent).
// +seaplane:upstream-reduced-object=hypershiftv1beta1.EtcdSpec
type EtcdSpec struct {
	// managementType defines how the etcd cluster is managed. Platform-owned:
	// the operator always renders Managed.
	// +k8s:openapi-gen=false
	// +seaplane:write-mode=service-set
	// +optional
	ManagementType EtcdManagementType `json:"managementType,omitzero"`

	// managed specifies the behavior of an etcd cluster managed by HyperShift.
	// +k8s:openapi-gen=true
	// +seaplane:write-mode=immutable
	// +optional
	Managed *ManagedEtcdSpec `json:"managed,omitempty"`

	// unmanaged specifies configuration for an externally managed etcd
	// cluster. Platform-owned: not supported by Seaplane.
	// +k8s:openapi-gen=false
	// +seaplane:write-mode=service-set
	// +optional
	Unmanaged string `json:"unmanaged,omitempty"`
}

// EtcdManagementType is a placeholder type for the platform-owned etcd
// management discriminator. Struct-shaped so the internal string value never
// survives the projection roundtrip.
type EtcdManagementType struct{}

// ManagedEtcdSpec is a Seaplane-owned mirror of
// hypershiftv1beta1.ManagedEtcdSpec exposing only the backup configuration.
// +seaplane:upstream-reduced-object=hypershiftv1beta1.ManagedEtcdSpec
type ManagedEtcdSpec struct {
	// backup defines the backup configuration for managed etcd, including
	// optional KMS key settings for artifact encryption in cloud storage.
	// This configuration is only used when an HCPEtcdBackup CR exists.
	// The KMS key is set at cluster creation; upstream marks the managed
	// etcd block immutable.
	// +k8s:openapi-gen=true
	// +seaplane:write-mode=immutable
	// +optional
	Backup *HCPEtcdBackupConfig `json:"backup,omitempty"`

	// storage specifies how etcd data is persisted. Platform-owned: the
	// operator renders the default persistent-volume storage.
	// +k8s:openapi-gen=false
	// +seaplane:write-mode=service-set
	// +optional
	Storage string `json:"storage,omitempty"`

	// scheduling specifies scheduling constraints for etcd pods. Platform-owned.
	// +k8s:openapi-gen=false
	// +seaplane:write-mode=service-set
	// +optional
	Scheduling string `json:"scheduling,omitempty"`

	// shards defines additional etcd shards. Platform-owned.
	// +k8s:openapi-gen=false
	// +seaplane:write-mode=service-set
	// +optional
	Shards string `json:"shards,omitempty"`
}

// HCPEtcdBackupConfigPlatform indicates the cloud platform for backup
// encryption configuration. Seaplane only supports AWS.
type HCPEtcdBackupConfigPlatform string

// HCPEtcdBackupConfig is a Seaplane-owned mirror of
// hypershiftv1beta1.HCPEtcdBackupConfig. Azure Key Vault encryption is not
// supported by Seaplane and the azure member is omitted.
// +seaplane:upstream-reduced-object=hypershiftv1beta1.HCPEtcdBackupConfig
// +kubebuilder:validation:XValidation:rule="!has(self.platform) || has(self.aws)",message="aws configuration is required when platform is AWS"
type HCPEtcdBackupConfig struct {
	// platform specifies the cloud platform for backup encryption configuration.
	// +unionDiscriminator
	// +seaplane:write-mode=immutable
	// +kubebuilder:validation:Enum=AWS
	// +required
	Platform HCPEtcdBackupConfigPlatform `json:"platform,omitempty"`

	// aws contains AWS-specific backup encryption configuration.
	// Required when platform is "AWS".
	// +optional
	// +unionMember
	// +seaplane:write-mode=immutable
	AWS HCPEtcdBackupConfigAWS `json:"aws,omitzero"`

	// azure contains Azure Key Vault encryption configuration. Platform-owned:
	// Seaplane only supports AWS, and the raw-JSON update path would otherwise
	// merge this field into the internal spec unchecked.
	// +k8s:openapi-gen=false
	// +seaplane:write-mode=service-set
	// +optional
	Azure string `json:"azure,omitempty"`
}

// HCPEtcdBackupConfigAWS defines AWS-specific encryption settings for etcd
// backups. It is a Seaplane-owned mirror of
// hypershiftv1beta1.HCPEtcdBackupConfigAWS.
// +seaplane:upstream-reduced-object=hypershiftv1beta1.HCPEtcdBackupConfigAWS
type HCPEtcdBackupConfigAWS struct {
	// kmsKeyARN is the ARN of the customer-owned AWS KMS key to use for
	// encrypting etcd backup artifacts in S3, isolated from the primary
	// control-plane encryption key. The key policy must grant
	// kms:Encrypt, kms:Decrypt, and kms:GenerateDataKey to the principal
	// used by the etcd backup upload (the credentials in the backup
	// storage configuration).
	// Changing the key affects only newly written backup artifacts;
	// previously written artifacts remain encrypted with the prior key.
	// +k8s:openapi-gen=true
	// +seaplane:write-mode=immutable
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:validation:XValidation:rule="self.matches('^arn:(aws|aws-cn|aws-us-gov):kms:[a-z0-9-]+:[0-9]{12}:key/[a-zA-Z0-9-]+$')",message="kmsKeyARN must be a valid AWS KMS key ARN (arn:<partition>:kms:<region>:<account-id>:key/<key-id>)"
	// +optional
	KMSKeyARN string `json:"kmsKeyARN,omitempty"`
}
