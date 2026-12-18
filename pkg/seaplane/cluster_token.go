// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package seaplane

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientauthentication "k8s.io/client-go/pkg/apis/clientauthentication/v1"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	clientcmdlatest "k8s.io/client-go/tools/clientcmd/api/latest"

	seaplaneclientset "github.com/openshift-online/rosa-seaplane-api/clientset"
	"github.com/openshift-online/rosa-seaplane-api/clientset/platform"
)

// tokenExpirySkew is taken off the expiry the Platform API reports before it
// is handed to kubectl. kubectl reuses a credential until the moment it
// expires, so without a margin a client clock running behind the
// kube-apiserver's sends tokens the server already considers expired.
const tokenExpirySkew = time.Minute

// Error codes the Platform API returns from the cluster token endpoint.
const (
	clusterTokenUnavailableCode = "CLUSTER-TOKEN-001"
	clusterTokenIdentityCode    = "CLUSTER-TOKEN-002"
)

// ClusterLoginToken is the Platform API's cluster token response.
type ClusterLoginToken struct {
	Token               string    `json:"token"`
	ExpirationTimestamp time.Time `json:"expirationTimestamp"`
}

// platformAPITimeout bounds each Platform API call made for a login. kubectl
// waits on its credential plugin, so a call that never returns would hang every
// kubectl command. It matches the timeout the runtime uses to set up the client.
var platformAPITimeout = 30 * time.Second

// kubeconfigExecutable resolves the exec command written into a generated
// kubeconfig. A variable so tests can assert the path that gets written.
var kubeconfigExecutable = os.Executable

// usable reports whether a token has enough life left to hand to kubectl: more
// than tokenMinRemaining after the expiry skew is taken off.
func usable(token ClusterLoginToken, now time.Time) bool {
	return now.Add(tokenMinRemaining).Before(token.ExpirationTimestamp.Add(-tokenExpirySkew))
}

// RequestClusterToken asks the Platform API for a new hosted-cluster login token.
func RequestClusterToken(ctx context.Context, client seaplaneclientset.Interface, name string) (ClusterLoginToken, error) {
	ctx, cancel := context.WithTimeout(ctx, platformAPITimeout)
	defer cancel()
	data, err := client.SeaplaneV1alpha1().RESTClient().Post().
		Resource("clusters").Name(name).SubResource("token").DoRaw(ctx)
	if err != nil {
		return ClusterLoginToken{}, clusterTokenError(name, err, data)
	}
	var token ClusterLoginToken
	if err := json.Unmarshal(data, &token); err != nil {
		return ClusterLoginToken{}, fmt.Errorf("decode cluster token response: %w", err)
	}
	if token.Token == "" {
		return ClusterLoginToken{}, fmt.Errorf("platform API returned no cluster token")
	}
	// The API issues tokens with a fixed lifetime, so a token that is not usable
	// on arrival means this machine's clock is wrong.
	if !usable(token, time.Now()) {
		return ClusterLoginToken{}, fmt.Errorf("platform API returned a cluster token that expires at %s, "+
			"too soon to use; check that this machine's clock is correct", token.ExpirationTimestamp.Format(time.RFC3339))
	}
	return token, nil
}

// ClusterToken returns an ExecCredential for the cluster. A token in the cache
// is reused while it has life left, because kubectl keeps credentials only in
// memory and so runs the plugin again for every command; without the cache each
// of those would be a Platform API call and a KMS signature. A nil cache always
// requests a new token.
//
// Caching is best effort: if a new token cannot be stored, the credential is
// still returned and storeErr says why.
func ClusterToken(ctx context.Context, client seaplaneclientset.Interface, name string,
	cache *TokenCache) (credential *clientauthentication.ExecCredential, storeErr error, err error) {
	if token, ok := cache.Load(); ok {
		return execCredential(token), nil, nil
	}
	token, err := RequestClusterToken(ctx, client, name)
	if err != nil {
		return nil, nil, err
	}
	return execCredential(token), cache.Store(token), nil
}

func execCredential(token ClusterLoginToken) *clientauthentication.ExecCredential {
	expiration := metav1.NewTime(token.ExpirationTimestamp.Add(-tokenExpirySkew))
	return &clientauthentication.ExecCredential{
		TypeMeta: metav1.TypeMeta{APIVersion: clientauthentication.SchemeGroupVersion.String(), Kind: "ExecCredential"},
		Status: &clientauthentication.ExecCredentialStatus{
			Token:               token.Token,
			ExpirationTimestamp: &expiration,
		},
	}
}

// clusterTokenError turns the token endpoint's refusals into something a user
// can act on. kubectl prints the plugin's stderr, so this is all they see.
//
// The client cannot decode the Platform API's Status body, so its error reads
// only "unknown"; the API's message, which carries the error code, is taken
// from the response body instead.
func clusterTokenError(name string, err error, body []byte) error {
	var status struct {
		Message string `json:"message"`
	}
	detail := err.Error()
	if json.Unmarshal(body, &status) == nil && status.Message != "" {
		detail = status.Message
	}
	switch {
	case apierrors.IsNotFound(err) && strings.Contains(detail, clusterTokenUnavailableCode):
		return fmt.Errorf("AWS IAM login is not available for cluster %q: its region has no AWS IAM login "+
			"issuer configured (%s)", name, detail)
	case apierrors.IsNotFound(err):
		return fmt.Errorf("cluster %q not found (%s)", name, detail)
	case apierrors.IsForbidden(err) && strings.Contains(detail, clusterTokenIdentityCode):
		return fmt.Errorf("your AWS identity cannot be used for AWS IAM login: log in as an IAM user "+
			"or with an IAM role (%s)", detail)
	case apierrors.IsForbidden(err):
		return fmt.Errorf("your AWS identity is not allowed to log in to cluster %q: it needs a Platform API "+
			"policy granting ClusterAuthenticate on the cluster (%s)", name, detail)
	}
	return fmt.Errorf("request cluster token: %s", detail)
}

func ClusterKubeconfig(ctx context.Context, client seaplaneclientset.Interface, name, apiURL, region, profile string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, platformAPITimeout)
	defer cancel()
	cluster, err := client.SeaplaneV1alpha1().Clusters().Get(ctx, name, platform.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get target cluster: %w", err)
	}
	endpoint := cluster.Status.ControlPlaneEndpoint
	if endpoint.Host == "" {
		return nil, fmt.Errorf("cluster %q has no control plane endpoint yet", name)
	}
	port := endpoint.Port
	if port == 0 {
		port = 6443
	}

	executable, err := kubeconfigExecutable()
	if err != nil {
		return nil, fmt.Errorf("resolve ROSA executable for kubeconfig: %w", err)
	}

	// An empty region or profile is left out so the plugin resolves it the same
	// way this command did, rather than receiving an explicit empty value.
	execArgs := []string{"create", "token", "--cluster", name, "--seaplane-url", apiURL}
	if region != "" {
		execArgs = append(execArgs, "--region", region)
	}
	if profile != "" {
		execArgs = append(execArgs, "--profile", profile)
	}
	config := clientcmdapi.NewConfig()
	config.Clusters[name] = &clientcmdapi.Cluster{Server: "https://" + net.JoinHostPort(endpoint.Host, strconv.Itoa(int(port)))}
	config.AuthInfos[name] = &clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{
		Command:         executable,
		Args:            execArgs,
		APIVersion:      clientauthentication.SchemeGroupVersion.String(),
		InteractiveMode: clientcmdapi.NeverExecInteractiveMode,
		InstallHint: "The ROSA CLI (rosa) must be installed to log in to this cluster. " +
			"Run 'rosa create kubeconfig' to regenerate this file for this machine.",
	}}
	config.Contexts[name] = &clientcmdapi.Context{Cluster: name, AuthInfo: name}
	config.CurrentContext = name
	// Equivalent to clientcmd.Write, without vendoring the kubeconfig loading,
	// merging and validation machinery that comes with that package.
	return runtime.Encode(clientcmdlatest.Codec, config)
}
