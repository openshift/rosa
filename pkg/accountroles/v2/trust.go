// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package v2

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws/arn"
)

type trustDocument map[string]interface{}

func parseTrust(policy string) (trustDocument, []map[string]interface{}, error) {
	// IAM GetRole returns a URL-encoded document; accept plain JSON as well.
	if !json.Valid([]byte(policy)) {
		decoded, err := url.QueryUnescape(policy)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid encoded trust policy: %w", err)
		}
		policy = decoded
	}
	var doc trustDocument
	if err := json.Unmarshal([]byte(policy), &doc); err != nil {
		return nil, nil, fmt.Errorf("invalid trust policy: %w", err)
	}
	var raw []interface{}
	switch statements := doc["Statement"].(type) {
	case []interface{}:
		raw = statements
	case map[string]interface{}:
		raw = []interface{}{statements}
	default:
		return nil, nil, fmt.Errorf("unsupported trust policy statements")
	}
	if len(raw) == 0 {
		return nil, nil, fmt.Errorf("trust policy has no statements")
	}
	statements := make([]map[string]interface{}, 0, len(raw))
	for _, value := range raw {
		statement, ok := value.(map[string]interface{})
		if !ok {
			return nil, nil, fmt.Errorf("unsupported trust policy statement")
		}
		statements = append(statements, statement)
	}
	return doc, statements, nil
}

func stringValues(value interface{}) ([]string, error) {
	switch v := value.(type) {
	case string:
		if v != "" {
			return []string{v}, nil
		}
	case []interface{}:
		result := make([]string, 0, len(v))
		for _, item := range v {
			str, ok := item.(string)
			if !ok || str == "" {
				return nil, fmt.Errorf("unsupported trust policy value")
			}
			result = append(result, str)
		}
		if len(result) > 0 {
			return result, nil
		}
	}
	return nil, fmt.Errorf("unsupported trust policy value")
}

// mergeTrust changes only explicit trust for this jump role. Ambiguous or broad
// AWS trust is refused rather than silently migrating a v1/unmanaged role.
func mergeTrust(policy, jumpRole, accountID string) (string, bool, error) {
	doc, statements, err := parseTrust(policy)
	if err != nil {
		return "", false, err
	}
	result := make([]map[string]interface{}, 0, len(statements)+1)
	found, changed := false, false
	for _, statement := range statements {
		if statement["Effect"] == "Deny" {
			result = append(result, statement)
			continue
		}
		if statement["Effect"] != "Allow" {
			return "", false, fmt.Errorf("unsupported trust policy effect")
		}
		for key := range statement {
			if !slices.Contains([]string{"Sid", "Effect", "Principal", "Action", "Condition"}, key) {
				return "", false, fmt.Errorf("unsupported trust policy field %q", key)
			}
		}
		actions, actionErr := stringValues(statement["Action"])
		if actionErr != nil {
			return "", false, actionErr
		}
		for _, action := range actions {
			if strings.ContainsAny(action, "*?") {
				return "", false, fmt.Errorf("wildcard trust actions are incompatible")
			}
		}
		principal, ok := statement["Principal"].(map[string]interface{})
		if !ok {
			return "", false, fmt.Errorf("wildcard or unsupported trust principal")
		}
		if len(principal) == 0 {
			return "", false, fmt.Errorf("empty trust principal")
		}
		awsPrincipal, hasAWS := principal["AWS"]
		allowsAssumeRole := slices.ContainsFunc(actions, func(action string) bool {
			return strings.EqualFold(action, "sts:AssumeRole")
		})
		if !hasAWS || !allowsAssumeRole {
			result = append(result, statement)
			continue
		}
		principals, principalErr := stringValues(awsPrincipal)
		if principalErr != nil {
			return "", false, principalErr
		}
		for _, value := range principals {
			parsed, parseErr := arn.Parse(value)
			if parseErr != nil || parsed.Service != "iam" || !strings.HasPrefix(parsed.Resource, "role/") ||
				strings.ContainsAny(value, "*?") {
				return "", false, fmt.Errorf("broad or unsupported AWS trust principal %q", value)
			}
		}
		if !slices.Contains(principals, jumpRole) {
			result = append(result, statement)
			continue
		}
		found = true
		conditions := map[string]interface{}{}
		if value, exists := statement["Condition"]; exists {
			var valid bool
			conditions, valid = value.(map[string]interface{})
			if !valid {
				return "", false, fmt.Errorf("unsupported trust conditions")
			}
		}
		hasExternalID := false
		for operator, raw := range conditions {
			block, valid := raw.(map[string]interface{})
			if !valid {
				return "", false, fmt.Errorf("unsupported trust condition %q", operator)
			}
			for key, value := range block {
				if !strings.EqualFold(key, "sts:ExternalId") {
					continue
				}
				ids, valueErr := stringValues(value)
				if valueErr != nil || operator != "StringEquals" || len(ids) != 1 || ids[0] != accountID {
					return "", false, fmt.Errorf("existing jump-role trust has an incompatible ExternalId condition")
				}
				hasExternalID = true
			}
		}
		if hasExternalID {
			result = append(result, statement)
			continue
		}
		changed = true
		// Clone only the statement we change, leaving other principals' conditions intact.
		copyData, _ := json.Marshal(statement)
		var current map[string]interface{}
		_ = json.Unmarshal(copyData, &current)
		if len(principals) > 1 || len(principal) > 1 {
			remaining := make([]string, 0, len(principals)-1)
			for _, value := range principals {
				if value != jumpRole {
					remaining = append(remaining, value)
				}
			}
			if len(remaining) == 0 {
				delete(principal, "AWS")
			} else {
				principal["AWS"] = remaining
			}
			result = append(result, statement)
			delete(current, "Sid")
		}
		current["Principal"] = map[string]interface{}{"AWS": jumpRole}
		currentConditions, _ := current["Condition"].(map[string]interface{})
		if currentConditions == nil {
			currentConditions = map[string]interface{}{}
		}
		equals, _ := currentConditions["StringEquals"].(map[string]interface{})
		if equals == nil {
			equals = map[string]interface{}{}
		}
		equals["sts:ExternalId"] = accountID
		currentConditions["StringEquals"] = equals
		current["Condition"] = currentConditions
		result = append(result, current)
	}
	if !found {
		changed = true
		result = append(result, map[string]interface{}{
			"Effect": "Allow", "Principal": map[string]interface{}{"AWS": jumpRole}, "Action": "sts:AssumeRole",
			"Condition": map[string]interface{}{"StringEquals": map[string]interface{}{"sts:ExternalId": accountID}},
		})
	}
	if !changed {
		return policy, false, nil
	}
	doc["Statement"] = result
	data, err := json.Marshal(doc)
	return string(data), true, err
}

func sameTrust(expected, actual string) bool {
	expectedDoc, _, expectedErr := parseTrust(expected)
	actualDoc, _, actualErr := parseTrust(actual)
	return expectedErr == nil && actualErr == nil &&
		reflect.DeepEqual(normalizeTrustValue(expectedDoc), normalizeTrustValue(actualDoc))
}

// IAM can return equivalent single values as arrays, and reorder statements.
func normalizeTrustValue(value interface{}) interface{} {
	switch v := value.(type) {
	case trustDocument:
		return normalizeTrustValue(map[string]interface{}(v))
	case map[string]interface{}:
		result := map[string]interface{}{}
		for key, item := range v {
			result[key] = normalizeTrustValue(item)
		}
		return result
	case []interface{}:
		if len(v) == 1 {
			return normalizeTrustValue(v[0])
		}
		result := make([]string, 0, len(v))
		for _, item := range v {
			data, _ := json.Marshal(normalizeTrustValue(item))
			result = append(result, string(data))
		}
		sort.Strings(result)
		return result
	default:
		return value
	}
}
