// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package seaplane

import (
	"context"
	"encoding/json"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"

	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	seaplaneclientset "github.com/openshift-online/rosa-seaplane-api/clientset"
)

const (
	// ImageMirrorTypeDigest is the only image mirror type supported by the
	// Platform API.
	ImageMirrorTypeDigest = "digest"
)

// ImageMirror is a Day 2 image mirror configured through the Platform API.
type ImageMirror struct {
	ID                  string       `json:"id"`
	Type                string       `json:"type,omitempty"`
	Source              string       `json:"source"`
	Mirrors             []string     `json:"mirrors"`
	CreationTimestamp   *metav1.Time `json:"creationTimestamp,omitempty"`
	LastUpdateTimestamp *metav1.Time `json:"lastUpdateTimestamp,omitempty"`
}

type imageMirrorList struct {
	Kind  string        `json:"kind,omitempty"`
	Total int           `json:"total,omitempty"`
	Items []ImageMirror `json:"items"`
}

type imageMirrorPayload struct {
	ID      string   `json:"id,omitempty"`
	Type    string   `json:"type,omitempty"`
	Source  string   `json:"source,omitempty"`
	Mirrors []string `json:"mirrors,omitempty"`
}

// ImageMirrorClient reuses the SDK's authenticated transport for the native
// image mirror endpoints, which are not yet represented in the generated SDK.
type ImageMirrorClient struct {
	client rest.Interface
}

// NewImageMirrorClient returns a client for the cluster-scoped image mirror API.
func NewImageMirrorClient(client seaplaneclientset.Interface) *ImageMirrorClient {
	return &ImageMirrorClient{client: client.SeaplaneV1alpha1().RESTClient()}
}

// ResolveReadyImageMirrorCluster resolves a cluster by name or UID and requires
// it to be Ready before image mirror mutations.
func ResolveReadyImageMirrorCluster(
	ctx context.Context, client seaplaneclientset.Interface, clusterKey string,
) (*v1alpha1.Cluster, error) {
	cluster, err := ResolveCluster(ctx, client, clusterKey)
	if err != nil {
		return nil, err
	}
	if cluster.Status.Phase != v1alpha1.ClusterPhaseReady {
		return nil, fmt.Errorf(
			"cluster '%s' is not ready. Image mirrors can only be configured on ready clusters", clusterKey)
	}
	return cluster, nil
}

// ValidateImageMirrorType rejects unsupported image mirror types.
func ValidateImageMirrorType(mirrorType string) error {
	if mirrorType != "" && mirrorType != ImageMirrorTypeDigest {
		return fmt.Errorf("type must be '%s' if specified", ImageMirrorTypeDigest)
	}
	return nil
}

func decodeImageMirror(data []byte) (*ImageMirror, error) {
	var mirror ImageMirror
	if err := json.Unmarshal(data, &mirror); err != nil {
		return nil, fmt.Errorf("decode image mirror: %w", err)
	}
	if mirror.ID == "" {
		return nil, fmt.Errorf("image mirror response has no ID")
	}
	if mirror.Type == "" {
		mirror.Type = ImageMirrorTypeDigest
	}
	if mirror.Mirrors == nil {
		mirror.Mirrors = []string{}
	}
	return &mirror, nil
}

func imageMirrorResultError(result rest.Result, err error) error {
	body, _ := result.Raw()
	return WithAPIErrorBodyDetails(err, body)
}

// Create creates an image mirror on a Ready cluster.
func (c *ImageMirrorClient) Create(ctx context.Context, clusterName string, mirror ImageMirror) (*ImageMirror, error) {
	if clusterName == "" {
		return nil, fmt.Errorf("cluster name is required")
	}
	payload := imageMirrorPayload{
		ID:      mirror.ID,
		Type:    mirror.Type,
		Source:  mirror.Source,
		Mirrors: mirror.Mirrors,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode image mirror: %w", err)
	}
	result := c.client.Post().
		Resource("clusters").
		Name(clusterName).
		SubResource("image_mirrors").
		SetHeader("Content-Type", "application/json").
		Body(data).
		Do(ctx)
	if err := result.Error(); err != nil {
		return nil, imageMirrorResultError(result, err)
	}
	raw, err := result.Raw()
	if err != nil {
		return nil, fmt.Errorf("read image mirror response: %w", err)
	}
	return decodeImageMirror(raw)
}

// List returns the image mirrors configured on a cluster, sorted by ID.
func (c *ImageMirrorClient) List(ctx context.Context, clusterName string) ([]ImageMirror, error) {
	if clusterName == "" {
		return nil, fmt.Errorf("cluster name is required")
	}
	result := c.client.Get().
		Resource("clusters").
		Name(clusterName).
		SubResource("image_mirrors").
		Do(ctx)
	if err := result.Error(); err != nil {
		return nil, imageMirrorResultError(result, err)
	}
	raw, err := result.Raw()
	if err != nil {
		return nil, fmt.Errorf("read image mirror list response: %w", err)
	}
	var response imageMirrorList
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("decode image mirror list: %w", err)
	}
	if response.Items == nil {
		response.Items = []ImageMirror{}
	}
	for i := range response.Items {
		if response.Items[i].Type == "" {
			response.Items[i].Type = ImageMirrorTypeDigest
		}
		if response.Items[i].Mirrors == nil {
			response.Items[i].Mirrors = []string{}
		}
	}
	return response.Items, nil
}

// Get returns one image mirror configured on a cluster.
func (c *ImageMirrorClient) Get(ctx context.Context, clusterName, mirrorID string) (*ImageMirror, error) {
	if clusterName == "" {
		return nil, fmt.Errorf("cluster name is required")
	}
	if mirrorID == "" {
		return nil, fmt.Errorf("image mirror ID is required")
	}
	result := c.client.Get().
		Resource("clusters").
		Name(clusterName).
		SubResource("image_mirrors", mirrorID).
		Do(ctx)
	if err := result.Error(); err != nil {
		return nil, imageMirrorResultError(result, err)
	}
	raw, err := result.Raw()
	if err != nil {
		return nil, fmt.Errorf("read image mirror response: %w", err)
	}
	return decodeImageMirror(raw)
}

// Update replaces the mirrors list of an existing image mirror. The ID, type,
// and source are immutable.
func (c *ImageMirrorClient) Update(
	ctx context.Context, clusterName, mirrorID string, mirrors []string,
) (*ImageMirror, error) {
	if clusterName == "" {
		return nil, fmt.Errorf("cluster name is required")
	}
	if mirrorID == "" {
		return nil, fmt.Errorf("image mirror ID is required")
	}
	data, err := json.Marshal(imageMirrorPayload{Mirrors: mirrors})
	if err != nil {
		return nil, fmt.Errorf("encode image mirror update: %w", err)
	}
	result := c.client.Patch(types.MergePatchType).
		Resource("clusters").
		Name(clusterName).
		SubResource("image_mirrors", mirrorID).
		SetHeader("Content-Type", string(types.MergePatchType)).
		Body(data).
		Do(ctx)
	if err := result.Error(); err != nil {
		return nil, imageMirrorResultError(result, err)
	}
	raw, err := result.Raw()
	if err != nil {
		return nil, fmt.Errorf("read image mirror response: %w", err)
	}
	return decodeImageMirror(raw)
}

// Delete removes an image mirror from a cluster.
func (c *ImageMirrorClient) Delete(ctx context.Context, clusterName, mirrorID string) error {
	if clusterName == "" {
		return fmt.Errorf("cluster name is required")
	}
	if mirrorID == "" {
		return fmt.Errorf("image mirror ID is required")
	}
	result := c.client.Delete().
		Resource("clusters").
		Name(clusterName).
		SubResource("image_mirrors", mirrorID).
		Do(ctx)
	if err := result.Error(); err != nil {
		return imageMirrorResultError(result, err)
	}
	return nil
}
