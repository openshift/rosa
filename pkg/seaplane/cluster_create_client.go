// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package seaplane

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"k8s.io/client-go/rest"

	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	seaplaneclientset "github.com/openshift-online/rosa-seaplane-api/clientset"
	"github.com/openshift-online/rosa-seaplane-api/clientset/platform"
)

// ClusterCreateFields adds spec.channel to the existing proxy and trust bundle
// overrides. The pinned SDK only exposes the nested HyperShift channel.
type ClusterCreateFields struct {
	Channel         string
	Proxy           *ClusterProxy
	TrustBundleFile string
}

// WithClusterCreateFields extends create requests through the authenticated SDK client.
func WithClusterCreateFields(client seaplaneclientset.Interface,
	fields ClusterCreateFields) seaplaneclientset.Interface {
	if fields.Channel == "" && fields.Proxy == nil && fields.TrustBundleFile == "" {
		return client
	}
	return &clusterCreateClientset{Interface: client, fields: fields}
}

type clusterCreateClientset struct {
	seaplaneclientset.Interface
	fields ClusterCreateFields
}

func (c *clusterCreateClientset) SeaplaneV1alpha1() platform.V1alpha1PublicInterface {
	return &clusterCreatePublicClient{
		V1alpha1PublicInterface: c.Interface.SeaplaneV1alpha1(),
		fields:                  c.fields,
	}
}

type clusterCreatePublicClient struct {
	platform.V1alpha1PublicInterface
	fields ClusterCreateFields
}

func (c *clusterCreatePublicClient) Clusters() platform.ClusterInterface {
	return &clusterCreateClient{
		ClusterInterface: c.V1alpha1PublicInterface.Clusters(), restClient: c.RESTClient(),
		fields: c.fields,
	}
}

type clusterCreateClient struct {
	platform.ClusterInterface
	restClient rest.Interface
	fields     ClusterCreateFields
}

// Embed the SDK request to preserve all other fields.
type clusterCreateRequest struct {
	*v1alpha1.Cluster
	Spec clusterCreateSpec `json:"spec"`
}

type clusterCreateSpec struct {
	v1alpha1.ClusterSpec
	Channel               string                  `json:"channel,omitempty"`
	HostedCluster         clusterCreateHostedSpec `json:"hostedCluster"`
	AdditionalTrustBundle *string                 `json:"additionalTrustBundle,omitempty"`
}

type clusterCreateHostedSpec struct {
	v1alpha1.HostedClusterSpecPassthrough
	Configuration *clusterCreateConfiguration `json:"configuration,omitempty"`
}

type clusterCreateConfiguration struct {
	*v1alpha1.ClusterConfiguration
	Proxy *ClusterProxy `json:"proxy,omitempty"`
}

func (c *clusterCreateClient) Create(ctx context.Context, obj *v1alpha1.Cluster,
	_ platform.CreateOptions) (*v1alpha1.Cluster, error) {
	if obj == nil {
		return nil, fmt.Errorf("cluster is required")
	}
	request := clusterCreateRequest{
		Cluster: obj,
		Spec: clusterCreateSpec{
			ClusterSpec: obj.Spec,
			Channel:     c.fields.Channel,
			HostedCluster: clusterCreateHostedSpec{
				HostedClusterSpecPassthrough: obj.Spec.HostedCluster,
			},
		},
	}
	if configuration := obj.Spec.HostedCluster.Configuration; configuration != nil || c.fields.Proxy != nil {
		request.Spec.HostedCluster.Configuration = &clusterCreateConfiguration{
			ClusterConfiguration: configuration, Proxy: c.fields.Proxy,
		}
	}
	if c.fields.TrustBundleFile != "" {
		bundle, err := os.ReadFile(c.fields.TrustBundleFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read additional trust bundle file: %w", err)
		}
		contents := string(bundle)
		request.Spec.AdditionalTrustBundle = &contents
	}
	data, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("failed to encode cluster create request: %w", err)
	}
	result := c.restClient.Post().Resource("clusters").
		SetHeader("Content-Type", "application/json").Body(data).Do(ctx)
	if err := result.Error(); err != nil {
		return nil, err
	}
	response, err := result.Raw()
	if err != nil {
		return nil, err
	}
	description, err := DecodeClusterDescription(response)
	if err != nil {
		return nil, err
	}
	return description.Cluster, nil
}
