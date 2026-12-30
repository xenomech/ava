package hub

import (
	"context"
	"testing"
	"time"

	"ava/api/internal/model"
	hubrepo "ava/api/internal/repository/hub"
	tenantrepo "ava/api/internal/repository/tenant"
	"ava/api/pkg/serrors"

	"github.com/google/uuid"
)

// The embedded interfaces panic on anything a poll is not expected to call.
type fakeHubs struct {
	hubrepo.Repository
	auth *model.HubAuthorization
	hub  *model.Hub
}

func (f *fakeHubs) GetAuthorizationByDeviceCode(context.Context, string) (*model.HubAuthorization, error) {
	auth := *f.auth

	return &auth, nil
}

func (f *fakeHubs) TouchAuthorizationPoll(context.Context, uuid.UUID, time.Time) error { return nil }

func (f *fakeHubs) GetByIDUnscoped(context.Context, uuid.UUID) (*model.Hub, error) {
	return f.hub, nil
}

func (f *fakeHubs) RedeemAuthorization(context.Context, uuid.UUID) error {
	if f.auth.Status != model.HubAuthStatusApproved {
		return hubrepo.ErrAuthorizationNotFound
	}

	f.auth.Status = model.HubAuthStatusRedeemed

	return nil
}

func (f *fakeHubs) UpdateRefreshToken(_ context.Context, _ uuid.UUID, refreshToken string) error {
	f.hub.RefreshToken = refreshToken

	return nil
}

type fakeTenants struct{ tenantrepo.Repository }

func (fakeTenants) GetByID(_ context.Context, id uuid.UUID) (*model.Tenant, error) {
	return &model.Tenant{BaseModel: model.BaseModel{ID: id}, Slug: "home"}, nil
}

func pairing(status model.HubAuthStatus, hubStatus model.HubStatus, expiresIn time.Duration) *fakeHubs {
	hub := model.NewHub(uuid.New(), "pi", "original")
	hub.ID = uuid.New()
	hub.Status = hubStatus

	auth := model.NewHubAuthorization("device", "USER", "pi", time.Now().Add(expiresIn))
	auth.ID = uuid.New()
	auth.Status = status
	auth.HubID = &hub.ID

	return &fakeHubs{auth: auth, hub: hub}
}

func TestAnApprovedCodeIsGoodForOneSetOfTokens(t *testing.T) {
	repo := pairing(model.HubAuthStatusApproved, model.HubStatusActive, time.Minute)
	service := NewService(repo, fakeTenants{}, nil, nil, nil)

	tokens, err := service.Poll(context.Background(), "device")
	if err != nil {
		t.Fatalf("first poll: %v", err)
	}

	if _, err := service.Poll(context.Background(), "device"); !serrors.Is(err, ErrInvalidCode) {
		t.Fatalf("second poll = %v, want ErrInvalidCode", err)
	}

	if repo.hub.RefreshToken != tokens.RefreshToken {
		t.Error("the second poll replaced the refresh token the real hub is holding")
	}
}

func TestACodeThatShouldNotPairIssuesNothing(t *testing.T) {
	cases := []struct {
		name      string
		status    model.HubAuthStatus
		hub       model.HubStatus
		expiresIn time.Duration
		want      error
	}{
		{"approved but expired", model.HubAuthStatusApproved, model.HubStatusActive, -time.Minute, ErrExpiredCode},
		{"approved for a hub revoked since", model.HubAuthStatusApproved, model.HubStatusRevoked, time.Minute, ErrHubRevoked},
		{"pending", model.HubAuthStatusPending, model.HubStatusActive, time.Minute, ErrAuthorizationPending},
		{"pending and expired", model.HubAuthStatusPending, model.HubStatusActive, -time.Minute, ErrExpiredCode},
		{"denied", model.HubAuthStatusDenied, model.HubStatusActive, time.Minute, ErrAccessDenied},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := pairing(tc.status, tc.hub, tc.expiresIn)

			_, err := NewService(repo, fakeTenants{}, nil, nil, nil).Poll(context.Background(), "device")
			if !serrors.Is(err, tc.want) {
				t.Errorf("Poll() = %v, want %v", err, tc.want)
			}

			if repo.hub.RefreshToken != "original" {
				t.Error("a refused poll still rotated the refresh token")
			}
		})
	}
}
