package body_test

import (
	"context"
	"testing"
	"time"

	"chuongpl/calo-tracking/internal/features/body"
	"chuongpl/calo-tracking/internal/features/profile"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type stubRepo struct {
	rows      []*body.BodyMeasurement
	latest    *body.BodyMeasurement
	latestErr error
	saved     *body.BodyMeasurement
}

func (s *stubRepo) Create(_ context.Context, m *body.BodyMeasurement) (*body.BodyMeasurement, error) {
	s.saved = m
	return m, nil
}

func (s *stubRepo) List(_ context.Context, _ uuid.UUID, _, _ *time.Time, _ int) ([]*body.BodyMeasurement, error) {
	return s.rows, nil
}

func (s *stubRepo) GetLatest(_ context.Context, _ uuid.UUID) (*body.BodyMeasurement, error) {
	if s.latestErr != nil {
		return nil, s.latestErr
	}
	return s.latest, nil
}

// stubProfile cài sẵn HeightCm để test fallback, hoặc nil = chưa có hồ sơ.
type stubProfile struct {
	height *float64
}

func (s *stubProfile) Get(_ context.Context, _ uuid.UUID) (*profile.ProfileResponse, error) {
	return &profile.ProfileResponse{HeightCm: s.height}, nil
}

func (s *stubProfile) Upsert(_ context.Context, _ uuid.UUID, _ profile.UpdateProfileRequest) (*profile.ProfileResponse, error) {
	return nil, nil
}

func strptr(s string) *string { return &s }
func fptr(f float64) *float64 { return &f }

func TestService_Log_ComputesBMI(t *testing.T) {
	t.Parallel()
	repo := &stubRepo{}
	svc := body.NewService(repo, nil, nil)

	resp, err := svc.Log(context.Background(), uuid.New(), body.LogMeasurementRequest{
		WeightKg: 70,
		HeightCm: fptr(175),
	})
	require.NoError(t, err)
	require.NotNil(t, resp.BMI)
	assert.InDelta(t, 22.9, *resp.BMI, 0.1)
	assert.Equal(t, "manual", resp.Source)
	require.NotNil(t, repo.saved)
	require.NotNil(t, repo.saved.BMISnapshot)
}

func TestService_Log_FallsBackToProfileHeight(t *testing.T) {
	t.Parallel()
	repo := &stubRepo{}
	svc := body.NewService(repo, &stubProfile{height: fptr(175)}, nil)

	resp, err := svc.Log(context.Background(), uuid.New(), body.LogMeasurementRequest{
		WeightKg: 70,
	})
	require.NoError(t, err)
	require.NotNil(t, resp.BMI, "không kèm height thì fallback về hồ sơ để tính BMI")
	assert.InDelta(t, 22.9, *resp.BMI, 0.1)
}

func TestService_Log_RejectsFarFuture(t *testing.T) {
	t.Parallel()
	svc := body.NewService(&stubRepo{}, nil, nil)

	future := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
	_, err := svc.Log(context.Background(), uuid.New(), body.LogMeasurementRequest{
		MeasuredAt: &future,
		WeightKg:   70,
	})
	assert.ErrorIs(t, err, body.ErrMeasuredAtFuture)
}

func TestService_Log_AllowsBackfill(t *testing.T) {
	t.Parallel()
	repo := &stubRepo{}
	svc := body.NewService(repo, nil, nil)

	past := "2026-01-01T07:00:00Z"
	resp, err := svc.Log(context.Background(), uuid.New(), body.LogMeasurementRequest{
		MeasuredAt: &past,
		WeightKg:   72,
	})
	require.NoError(t, err)
	assert.Equal(t, past, resp.MeasuredAt)
	assert.Nil(t, resp.BMI, "không có height thì chưa tính BMI")
}

func TestService_Log_InvalidMeasuredAt(t *testing.T) {
	t.Parallel()
	svc := body.NewService(&stubRepo{}, nil, nil)
	_, err := svc.Log(context.Background(), uuid.New(), body.LogMeasurementRequest{
		MeasuredAt: strptr("01-01-2026"),
		WeightKg:   70,
	})
	require.Error(t, err)
}

func TestService_Latest_NotFound(t *testing.T) {
	t.Parallel()
	svc := body.NewService(&stubRepo{latestErr: gorm.ErrRecordNotFound}, nil, nil)
	_, err := svc.Latest(context.Background(), uuid.New())
	assert.ErrorIs(t, err, body.ErrMeasurementNotFound)
}

func TestService_Trend_Stats(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	mk := func(daysAgo int, w float64) *body.BodyMeasurement {
		return &body.BodyMeasurement{
			ID:         uuid.New(),
			MeasuredAt: now.AddDate(0, 0, -daysAgo),
			WeightKg:   w,
		}
	}
	// Repo trả mới nhất trước.
	repo := &stubRepo{rows: []*body.BodyMeasurement{mk(1, 70), mk(5, 71), mk(10, 72)}}
	svc := body.NewService(repo, nil, nil)

	resp, err := svc.Trend(context.Background(), uuid.New(), 30)
	require.NoError(t, err)
	assert.Equal(t, 30, resp.Days)
	assert.Equal(t, 3, resp.Count)
	require.NotNil(t, resp.MinWeight)
	assert.Equal(t, 70.0, *resp.MinWeight)
	require.NotNil(t, resp.MaxWeight)
	assert.Equal(t, 72.0, *resp.MaxWeight)
	require.NotNil(t, resp.AvgWeight)
	assert.InDelta(t, 71.0, *resp.AvgWeight, 0.01)
	require.NotNil(t, resp.Change)
	assert.InDelta(t, -2.0, *resp.Change, 0.01)
	require.Len(t, resp.Points, 3)
	assert.Equal(t, 72.0, resp.Points[0].WeightKg, "points xếp cũ nhất trước")
}

func TestService_Trend_Empty(t *testing.T) {
	t.Parallel()
	svc := body.NewService(&stubRepo{}, nil, nil)
	resp, err := svc.Trend(context.Background(), uuid.New(), 7)
	require.NoError(t, err)
	assert.Equal(t, 0, resp.Count)
	assert.Empty(t, resp.Points)
	assert.Nil(t, resp.AvgWeight)
}
