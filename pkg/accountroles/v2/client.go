// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

// Package v2 prepares installer roles for the Platform API account-access PoC.
package v2

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/openshift-online/rosa-seaplane-api/clientset/transport"
)

// AWSAccountAccessResponse identifies an environment/account assignment.
type AWSAccountAccessResponse struct {
	AssignmentID    string `json:"assignmentId"`
	ResourceVersion string `json:"resourceVersion"`
	State           string `json:"state"`
}

// InitializeAWSAccountAccessRequest contains the customer's role selection.
type InitializeAWSAccountAccessRequest struct {
	Prefix string `json:"prefix"`
	Path   string `json:"path"`
}

// InstallerRoleConfigResponse is the service-approved installer configuration.
type InstallerRoleConfigResponse struct {
	Assignment                AWSAccountAccessResponse `json:"assignment"`
	AccountID                 string                   `json:"accountId"`
	EnvironmentID             string                   `json:"environmentId"`
	RoleName                  string                   `json:"roleName"`
	Path                      string                   `json:"path"`
	InstallerRoleARN          string                   `json:"installerRoleArn"`
	ExternalID                string                   `json:"externalId"`
	JumpRoleARN               string                   `json:"jumpRoleArn"`
	InstallerManagedPolicyARN string                   `json:"installerManagedPolicyArn"`
	TrustPolicy               json.RawMessage          `json:"trustPolicy"`
	RequiredTags              map[string]string        `json:"requiredTags"`
	ConfigurationRevision     string                   `json:"configurationRevision"`
}

// ValidateAWSAccountAccessRequest identifies the configuration being completed.
type ValidateAWSAccountAccessRequest struct {
	AssignmentID          string `json:"assignmentId"`
	ResourceVersion       string `json:"resourceVersion"`
	ConfigurationRevision string `json:"configurationRevision"`
}

// Client calls only the three account-access setup endpoints.
type Client struct {
	endpoint   *url.URL
	httpClient *http.Client
}

// NewClient uses the same resolved AWS configuration and identity as IAM.
func NewClient(endpoint string, cfg aws.Config, region, accountID, callerARN string) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("invalid Platform API endpoint")
	}
	if cfg.Credentials == nil || region == "" || accountID == "" || callerARN == "" {
		return nil, fmt.Errorf("AWS configuration, region and caller identity are required")
	}
	return &Client{endpoint: u, httpClient: &http.Client{
		Transport:     transport.New(nil, cfg, region, accountID, callerARN),
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Initialize creates or retrieves the caller's assignment.
func (c *Client) Initialize(ctx context.Context,
	request InitializeAWSAccountAccessRequest) (*AWSAccountAccessResponse, error) {
	var result AWSAccountAccessResponse
	err := c.request(ctx, http.MethodPost, "/api/v0/aws-account-access", request, &result)
	return &result, err
}

// Configuration retrieves the approved role configuration without allocating resources.
func (c *Client) Configuration(ctx context.Context) (*InstallerRoleConfigResponse, error) {
	var result InstallerRoleConfigResponse
	err := c.request(ctx, http.MethodGet, "/api/v0/installer-role-config", nil, &result)
	return &result, err
}

// Complete validates IAM and marks the checked assignment Ready.
func (c *Client) Complete(ctx context.Context,
	request ValidateAWSAccountAccessRequest) (*AWSAccountAccessResponse, error) {
	var result AWSAccountAccessResponse
	err := c.request(ctx, http.MethodPut, "/api/v0/aws-account-access", request, &result)
	return &result, err
}

func (c *Client) request(ctx context.Context, method, path string, input, output interface{}) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return fmt.Errorf("failed to encode account-access request: %w", err)
		}
		body = bytes.NewReader(data)
	}
	// Preserve endpoint prefixes such as an API Gateway stage before signing.
	target := c.endpoint.JoinPath(path)
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("account-access %s: %w", method, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("failed to read account-access response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var status metav1.Status
		if json.Unmarshal(data, &status) != nil || status.Kind != "Status" {
			// Gateway errors use {"message": "..."}, rather than Kubernetes Status.
			// Keep the diagnostic fields without logging the entire response body.
			var gatewayError struct {
				Message string `json:"message"`
			}
			message := fmt.Sprintf("account-access %s %s failed: %s", method, target.EscapedPath(), response.Status)
			if json.Unmarshal(data, &gatewayError) == nil && gatewayError.Message != "" {
				message += ": " + gatewayError.Message
			}
			if errorType := response.Header.Get("X-Amzn-ErrorType"); errorType != "" {
				message += " (" + errorType + ")"
			}
			if requestID := response.Header.Get("X-Amzn-RequestId"); requestID != "" {
				message += "; request ID: " + requestID
			}
			status = metav1.Status{Status: metav1.StatusFailure, Message: message}
		}
		status.Code = int32(response.StatusCode)
		return &apierrors.StatusError{ErrStatus: status}
	}
	if err := json.Unmarshal(data, output); err != nil {
		return fmt.Errorf("failed to decode account-access response: %w", err)
	}
	return nil
}
