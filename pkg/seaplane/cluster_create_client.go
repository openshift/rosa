// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package seaplane

import (
	"context"
	"encoding/json"
	"fmt"

	"k8s.io/client-go/rest"

	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	seaplaneclientset "github.com/openshift-online/rosa-seaplane-api/clientset"
	"github.com/openshift-online/rosa-seaplane-api/clientset/platform"
)

// WithClusterCreateChannel adds spec.channel to the generated create request.
// The pinned SDK only knows spec.hostedCluster.channel, a different field.
// Remove this adapter once pathbind can map --channel to spec.channel directly.
func WithClusterCreateChannel(client seaplaneclientset.Interface, channel string) seaplaneclientset.Interface {
	if channel == "" {
		return client
	}
	return &channelClientset{Interface: client, channel: channel}
}

type channelClientset struct {
	seaplaneclientset.Interface
	channel string
}

func (c *channelClientset) SeaplaneV1alpha1() platform.V1alpha1PublicInterface {
	return &channelPublicClient{V1alpha1PublicInterface: c.Interface.SeaplaneV1alpha1(), channel: c.channel}
}

type channelPublicClient struct {
	platform.V1alpha1PublicInterface
	channel string
}

func (c *channelPublicClient) Clusters() platform.ClusterInterface {
	return &clusterCreateClient{
		ClusterInterface: c.V1alpha1PublicInterface.Clusters(),
		restClient:       c.RESTClient(),
		channel:          c.channel,
	}
}

type clusterCreateClient struct {
	platform.ClusterInterface
	restClient rest.Interface
	channel    string
}

type clusterCreateRequest struct {
	*v1alpha1.Cluster
	Spec clusterCreateSpec `json:"spec"`
}

type clusterCreateSpec struct {
	v1alpha1.ClusterSpec
	Channel string `json:"channel"`
}

func (c *clusterCreateClient) Create(ctx context.Context, obj *v1alpha1.Cluster,
	_ platform.CreateOptions) (*v1alpha1.Cluster, error) {
	if obj == nil {
		return nil, fmt.Errorf("cluster is required")
	}
	request := clusterCreateRequest{
		Cluster: obj,
		Spec:    clusterCreateSpec{ClusterSpec: obj.Spec, Channel: c.channel},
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
	created := &v1alpha1.Cluster{}
	if err := result.Into(created); err != nil {
		return nil, fmt.Errorf("failed to decode cluster response: %w", err)
	}
	return created, nil
}
