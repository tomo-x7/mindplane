package agent

import "context"

type PermissionOption struct {
	ID   string `json:"optionId"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type Permission struct {
	Title   string             `json:"title"`
	Details string             `json:"details,omitempty"`
	Options []PermissionOption `json:"options"`
}

type approvalKey struct{}

func WithApproval(ctx context.Context, ask func(context.Context, Permission) string) context.Context {
	return context.WithValue(ctx, approvalKey{}, ask)
}

func askApproval(ctx context.Context, request Permission) string {
	resolve, _ := ctx.Value(approvalKey{}).(func(context.Context, Permission) string)
	if resolve == nil || len(request.Options) == 0 {
		return ""
	}
	return resolve(ctx, request)
}
