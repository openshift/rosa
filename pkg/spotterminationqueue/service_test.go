// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package spotterminationqueue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cloudformationtypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type fakeAWSClient struct {
	region           string
	stacks           []*cloudformationtypes.Stack
	createStackErr   error
	getStackErr      error
	getRoleErr       error
	createCallCount  int
	getCallCount     int
	getRoleCallCount int
	lastStackName    string
	lastParams       map[string]string
	onGetCFStack     func()
}

func (f *fakeAWSClient) CreateStackWithParamsTags(_ context.Context, _ string, stackName string,
	stackParams, _ map[string]string) (*string, error) {
	f.createCallCount++
	f.lastStackName = stackName
	f.lastParams = stackParams
	if f.createStackErr != nil {
		return nil, f.createStackErr
	}
	return aws.String(stackName), nil
}

func (f *fakeAWSClient) GetCFStack(_ context.Context, _ string) (*cloudformationtypes.Stack, error) {
	f.getCallCount++
	if f.onGetCFStack != nil {
		f.onGetCFStack()
	}
	if f.getStackErr != nil {
		return nil, f.getStackErr
	}
	if len(f.stacks) == 0 {
		return nil, fmt.Errorf("no fake stacks configured")
	}
	stack := f.stacks[0]
	if len(f.stacks) > 1 {
		f.stacks = f.stacks[1:]
	}
	return stack, nil
}

func (f *fakeAWSClient) GetRoleByARN(_ string) (iamtypes.Role, error) {
	f.getRoleCallCount++
	if f.getRoleErr != nil {
		return iamtypes.Role{}, f.getRoleErr
	}
	return iamtypes.Role{}, nil
}

func (f *fakeAWSClient) GetRegion() string {
	return f.region
}

var _ = Describe("stack spec helpers", func() {
	It("builds deterministic resource names from a custom prefix", func() {
		spec := buildStackSpec("demo")
		Expect(spec.NamePrefix).To(Equal("demo"))
		Expect(spec.QueueName).To(Equal("demo-spot-termination-queue"))
		Expect(spec.EventRuleName).To(Equal("demo-spot-termination-events"))
		Expect(spec.StackName).To(Equal("demo-spot-termination-stack"))
	})

	It("falls back to the default prefix when none is provided", func() {
		spec := buildStackSpec("")
		Expect(spec.NamePrefix).To(Equal(defaultNamePrefix))
		Expect(spec.QueueName).To(Equal(defaultNamePrefix + "-queue"))
		Expect(spec.EventRuleName).To(Equal(defaultNamePrefix + "-events"))
		Expect(spec.StackName).To(Equal(defaultNamePrefix + "-stack"))
	})

	It("accepts a name prefix of exactly 40 characters", func() {
		name := "abcdefghij-klmnopqrst-uvwxyz012345678901"
		Expect(len(name)).To(Equal(40))
		Expect(validateNamePrefix(name)).To(Succeed())
	})

	It("rejects a name prefix longer than 40 characters", func() {
		name := "abcdefghij-klmnopqrst-uvwxyz0123456789-xy"
		Expect(len(name)).To(Equal(41))
		Expect(validateNamePrefix(name)).To(MatchError(ContainSubstring("at most 40 characters")))
	})

	It("rejects a name prefix with invalid characters", func() {
		Expect(validateNamePrefix("has_underscore")).To(MatchError(ContainSubstring("letters, numbers, and hyphens")))
		Expect(validateNamePrefix("has space")).To(MatchError(ContainSubstring("letters, numbers, and hyphens")))
	})

	It("accepts an empty name prefix (uses default)", func() {
		Expect(validateNamePrefix("")).To(Succeed())
	})

	It("accepts only auto mode", func() {
		Expect(validateMode("auto")).To(Succeed())
		Expect(validateMode("manual")).To(MatchError(ContainSubstring("only 'auto' is supported")))
	})

	It("creates the queue stack through the injected AWS client", func() {
		queueURL := "https://sqs.us-east-1.amazonaws.com/123456789012/rosa-spot-termination-queue"
		stack := &cloudformationtypes.Stack{
			StackStatus: cloudformationtypes.StackStatusCreateComplete,
			Outputs: []cloudformationtypes.Output{
				{
					OutputKey:   aws.String("QueueUrl"),
					OutputValue: aws.String(queueURL),
				},
			},
		}
		fakeClient := &fakeAWSClient{
			region: "us-east-1",
			stacks: []*cloudformationtypes.Stack{stack, stack},
		}

		result, err := NewService(fakeClient).CreateQueue(context.Background(), CreateInput{
			Name:                      "demo",
			NodePoolManagementRoleArn: "arn:aws:iam::123456789012:role/example-role",
			Mode:                      "auto",
			Region:                    "us-east-1",
		})
		Expect(err).ToNot(HaveOccurred())
		Expect(fakeClient.createCallCount).To(Equal(1))
		Expect(fakeClient.lastStackName).To(Equal("demo-spot-termination-stack"))
		Expect(fakeClient.lastParams).To(HaveKeyWithValue("QueueName", "demo-spot-termination-queue"))
		Expect(fakeClient.lastParams).To(HaveKeyWithValue("EventRuleName", "demo-spot-termination-events"))
		Expect(fakeClient.lastParams).To(HaveKeyWithValue(
			"NodePoolManagementRoleArn",
			"arn:aws:iam::123456789012:role/example-role",
		))
		Expect(fakeClient.getRoleCallCount).To(Equal(1))
		Expect(result.QueueURL).To(Equal(queueURL))
		Expect(result.Region).To(Equal("us-east-1"))
	})

	It("fails when the completed stack has no QueueUrl output", func() {
		stack := &cloudformationtypes.Stack{
			StackStatus: cloudformationtypes.StackStatusCreateComplete,
		}
		fakeClient := &fakeAWSClient{
			region: "us-east-1",
			stacks: []*cloudformationtypes.Stack{stack, stack},
		}

		_, err := NewService(fakeClient).CreateQueue(context.Background(), CreateInput{
			Name:                      "demo",
			NodePoolManagementRoleArn: "arn:aws:iam::123456789012:role/example-role",
			Mode:                      "auto",
			Region:                    "us-east-1",
		})
		Expect(err).To(MatchError(ContainSubstring("did not return QueueUrl output")))
	})

	It("fails when the stack ends in a terminal error state", func() {
		fakeClient := &fakeAWSClient{
			region: "us-east-1",
			stacks: []*cloudformationtypes.Stack{{
				StackStatus: cloudformationtypes.StackStatusCreateFailed,
			}},
		}

		_, err := NewService(fakeClient).CreateQueue(context.Background(), CreateInput{
			Name:                      "demo",
			NodePoolManagementRoleArn: "arn:aws:iam::123456789012:role/example-role",
			Mode:                      "auto",
			Region:                    "us-east-1",
		})
		Expect(err).To(MatchError(ContainSubstring("ended in CREATE_FAILED")))
	})

	It("fails when the nodepool management role cannot be validated", func() {
		fakeClient := &fakeAWSClient{
			region:     "us-east-1",
			getRoleErr: fmt.Errorf("role not found"),
		}

		_, err := NewService(fakeClient).CreateQueue(context.Background(), CreateInput{
			Name:                      "demo",
			NodePoolManagementRoleArn: "arn:aws:iam::123456789012:role/example-role",
			Mode:                      "auto",
			Region:                    "us-east-1",
		})
		Expect(err).To(MatchError(ContainSubstring("failed to validate nodepool-management-role-arn")))
		Expect(fakeClient.createCallCount).To(Equal(0))
	})

	It("fails when stack creation fails before polling", func() {
		fakeClient := &fakeAWSClient{
			region:         "us-east-1",
			createStackErr: fmt.Errorf("create failed"),
		}

		_, err := NewService(fakeClient).CreateQueue(context.Background(), CreateInput{
			Name:                      "demo",
			NodePoolManagementRoleArn: "arn:aws:iam::123456789012:role/example-role",
			Mode:                      "auto",
			Region:                    "us-east-1",
		})
		Expect(err).To(MatchError(ContainSubstring("failed to create spot termination stack")))
		Expect(fakeClient.getCallCount).To(Equal(0))
	})

	It("stops polling promptly when the caller's context is canceled", func() {
		// See guidelines/context-conventions.md: a retry or polling loop
		// must select on ctx.Done() rather than block on a bare time.Sleep,
		// so a canceled caller context is honored instead of outliving it.
		stack := &cloudformationtypes.Stack{
			StackStatus: cloudformationtypes.StackStatusCreateInProgress,
		}
		fakeClient := &fakeAWSClient{
			region: "us-east-1",
			stacks: []*cloudformationtypes.Stack{stack},
		}

		// Canceled up front rather than via a timed goroutine: the fake
		// client never reports a terminal status, so the only way
		// CreateQueue can return at all is by observing ctx.Done() on the
		// loop's first iteration. This keeps the test deterministic
		// instead of racing a real sleep against CI scheduling jitter.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		start := time.Now()
		_, err := NewService(fakeClient).CreateQueue(ctx, CreateInput{
			Name:                      "demo",
			NodePoolManagementRoleArn: "arn:aws:iam::123456789012:role/example-role",
			Mode:                      "auto",
			Region:                    "us-east-1",
		})
		elapsed := time.Since(start)

		Expect(errors.Is(err, context.Canceled)).To(BeTrue(),
			"CreateQueue must return context.Canceled when the caller context is already canceled")
		// The poll interval is 5s; returning near-instantly guards against
		// a regression back to a bare time.Sleep that ignores ctx.Done().
		Expect(elapsed).To(BeNumerically("<", 1*time.Second),
			"CreateQueue must return promptly on ctx.Done instead of waiting for the 5s poll interval")
	})

	It("stops polling promptly when the caller's context is canceled mid-poll", func() {
		// A context canceled before the call starts can't tell a real
		// select{ctx.Done(), time.After} loop apart from a weaker one that
		// only checks ctx.Err() once per iteration before sleeping: both
		// return immediately when ctx is already canceled going in. This
		// test establishes the wait boundary deterministically, via a hook
		// that cancels from inside the fake client's first GetCFStack call
		// rather than guessing at a fixed delay: by the time the loop
		// reaches its select, ctx is already canceled, but only after a
		// real poll iteration has happened on a live context.
		stack := &cloudformationtypes.Stack{
			StackStatus: cloudformationtypes.StackStatusCreateInProgress,
		}
		ctx, cancel := context.WithCancel(context.Background())
		fakeClient := &fakeAWSClient{
			region: "us-east-1",
			stacks: []*cloudformationtypes.Stack{stack},
			onGetCFStack: func() {
				cancel()
			},
		}

		start := time.Now()
		_, err := NewService(fakeClient).CreateQueue(ctx, CreateInput{
			Name:                      "demo",
			NodePoolManagementRoleArn: "arn:aws:iam::123456789012:role/example-role",
			Mode:                      "auto",
			Region:                    "us-east-1",
		})
		elapsed := time.Since(start)

		Expect(fakeClient.getCallCount).To(BeNumerically(">=", 1),
			"the cancellation hook must fire from a real GetCFStack call, not before one happens")
		Expect(errors.Is(err, context.Canceled)).To(BeTrue(),
			"CreateQueue must return context.Canceled when the context is canceled mid-poll")
		// The poll interval is 5s; returning well before that guards
		// against a regression that checks ctx.Err() only once per
		// iteration instead of racing the wait itself against ctx.Done().
		Expect(elapsed).To(BeNumerically("<", 2*time.Second),
			"CreateQueue must return promptly once ctx is canceled mid-wait, not wait out the 5s interval")
	})

	It("fails when describing the created stack returns an error", func() {
		fakeClient := &fakeAWSClient{
			region:      "us-east-1",
			stacks:      []*cloudformationtypes.Stack{{StackStatus: cloudformationtypes.StackStatusCreateComplete}},
			getStackErr: fmt.Errorf("describe failed"),
		}

		_, err := NewService(fakeClient).CreateQueue(context.Background(), CreateInput{
			Name:                      "demo",
			NodePoolManagementRoleArn: "arn:aws:iam::123456789012:role/example-role",
			Mode:                      "auto",
			Region:                    "us-east-1",
		})
		Expect(err).To(MatchError(ContainSubstring("failed waiting for spot termination stack creation")))
	})
})
