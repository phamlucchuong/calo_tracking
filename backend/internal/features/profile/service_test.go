package profile_test

import (
	"context"
	"testing"
	"time"

	"chuongpl/calo-tracking/internal/features/profile"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type stubRepo struct {
	row   *profile.UserProfile
	err   error
	saved *profile.UserProfile
}

func (s *stubRepo) GetByUserID(_ context.Context, _ uuid.UUID) (*profile.UserProfile, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.row == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return s.row, nil
}

func (s *stubRepo) Upsert(_ context.Context, p *profile.UserProfile) (*profile.UserProfile, error) {
	s.saved = p
	return p, nil
}

func strptr(s string) *string  { return &s }
func fptr(f float64) *float64  { return &f }
func dateptr(s string) *string { return &s }

func TestService_Upsert_CreatesWithTargets(t *testing.T) {
	t.Parallel()
	repo := &stubRepo{}
	svc := profile.NewService(repo, nil)
	uid := uuid.New()

	resp, err := svc.Upsert(context.Background(), uid, profile.UpdateProfileRequest{
		Sex:           strptr("male"),
		Birthdate:     dateptr("1996-06-01"),
		WeightKg:      fptr(70),
		HeightCm:      fptr(175),
		ActivityLevel: strptr("moderate"),
		GoalType:      strptr("cut"),
		WeeklyRateKg:  fptr(0.5),
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NotNil(t, resp.Targets, "đủ sex/tuổi/cân/cao phải có targets")
	assert.Equal(t, uid, resp.UserID)
	assert.True(t, resp.Onboarded)
	assert.Greater(t, resp.Targets.BMR, 1000.0)
	assert.Greater(t, resp.Targets.TDEE, resp.Targets.BMR)
	assert.Less(t, resp.Targets.CalorieTarget, resp.Targets.TDEE, "cut phải thấp hơn TDEE")
	assert.Greater(t, resp.Targets.ProteinG, 0.0)
	require.NotNil(t, repo.saved)
	assert.Equal(t, "moderate", repo.saved.ActivityLevel)
}

func TestService_Upsert_PartialKeepsOldValues(t *testing.T) {
	t.Parallel()
	bd := time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)
	repo := &stubRepo{row: &profile.UserProfile{
		UserID:        uuid.New(),
		Sex:           strptr("female"),
		Birthdate:     &bd,
		WeightKg:      fptr(60),
		HeightCm:      fptr(165),
		ActivityLevel: "light",
		GoalType:      "maintain",
		WeeklyRateKg:  0.5,
	}}
	svc := profile.NewService(repo, nil)

	resp, err := svc.Upsert(context.Background(), repo.row.UserID, profile.UpdateProfileRequest{
		GoalType: strptr("bulk"),
	})
	require.NoError(t, err)
	assert.Equal(t, "bulk", resp.GoalType)
	assert.Equal(t, "light", resp.ActivityLevel, "field không gửi phải giữ nguyên")
	require.NotNil(t, resp.Targets)
	assert.Greater(t, resp.Targets.CalorieTarget, resp.Targets.TDEE, "bulk phải cao hơn TDEE")
}

func TestService_Upsert_InvalidBirthdate(t *testing.T) {
	t.Parallel()
	svc := profile.NewService(&stubRepo{}, nil)

	// Tương lai.
	_, err := svc.Upsert(context.Background(), uuid.New(), profile.UpdateProfileRequest{
		Birthdate: dateptr("2100-01-01"),
	})
	assert.ErrorIs(t, err, profile.ErrInvalidBirthdate)

	// Tuổi < 10.
	_, err = svc.Upsert(context.Background(), uuid.New(), profile.UpdateProfileRequest{
		Birthdate: dateptr("2025-01-01"),
	})
	assert.ErrorIs(t, err, profile.ErrInvalidBirthdate)

	// Sai format.
	_, err = svc.Upsert(context.Background(), uuid.New(), profile.UpdateProfileRequest{
		Birthdate: dateptr("01-01-1990"),
	})
	assert.ErrorIs(t, err, profile.ErrInvalidBirthdate)
}

func TestService_Get_NotFound(t *testing.T) {
	t.Parallel()
	svc := profile.NewService(&stubRepo{err: gorm.ErrRecordNotFound}, nil)
	_, err := svc.Get(context.Background(), uuid.New())
	assert.ErrorIs(t, err, profile.ErrProfileNotFound)
}

func TestService_Get_NoTargetsWhenIncomplete(t *testing.T) {
	t.Parallel()
	repo := &stubRepo{row: &profile.UserProfile{
		UserID:        uuid.New(),
		ActivityLevel: "moderate",
		GoalType:      "maintain",
		WeeklyRateKg:  0.5,
	}}
	svc := profile.NewService(repo, nil)
	resp, err := svc.Get(context.Background(), repo.row.UserID)
	require.NoError(t, err)
	assert.Nil(t, resp.Targets, "thiếu cân/cao/tuổi/sex thì chưa tính targets")
	assert.False(t, resp.Onboarded)
	assert.Equal(t, profile.GoalModeWeightOnly, resp.GoalMode, "row cũ thiếu goal_mode phải fallback weight_only")
}

func TestService_Upsert_GoalConfigAndProgress(t *testing.T) {
	t.Parallel()
	bd := time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)
	uid := uuid.New()
	repo := &stubRepo{row: &profile.UserProfile{
		UserID:        uid,
		Sex:           strptr("male"),
		Birthdate:     &bd,
		WeightKg:      fptr(80),
		HeightCm:      fptr(175),
		ActivityLevel: "moderate",
		GoalType:      "maintain",
		WeeklyRateKg:  0.5,
	}}
	svc := profile.NewService(repo, nil)
	targetDate := time.Now().UTC().AddDate(0, 0, 70).Format("2006-01-02")

	resp, err := svc.Upsert(context.Background(), uid, profile.UpdateProfileRequest{
		GoalType:            strptr(profile.GoalLoseWeight),
		GoalMode:            strptr(profile.GoalModeTraining),
		TargetWeightKg:      fptr(70),
		GoalTargetDate:      &targetDate,
		TrainingDaysPerWeek: intptr(4),
	})
	require.NoError(t, err)
	assert.Equal(t, profile.GoalLoseWeight, resp.GoalType)
	assert.Equal(t, profile.GoalModeTraining, resp.GoalMode)
	assert.Equal(t, 4, resp.TrainingDaysPerWeek)
	require.NotNil(t, resp.GoalTargetDate)
	assert.Equal(t, targetDate, *resp.GoalTargetDate)
	require.NotNil(t, resp.DaysToTarget)
	assert.InDelta(t, 70, *resp.DaysToTarget, 1)
	require.NotNil(t, resp.RemainingKg)
	assert.InDelta(t, 10, *resp.RemainingKg, 0.01)
	require.NotNil(t, resp.RequiredWeeklyRateKg)
	assert.InDelta(t, 1.0, *resp.RequiredWeeklyRateKg, 0.01)
	assert.False(t, resp.GoalReached)
	require.NotNil(t, resp.Targets)
	assert.Less(t, resp.Targets.CalorieTarget, resp.Targets.TDEE, "giảm cân phải dưới TDEE")
}

func TestService_Upsert_InvalidTargetDate(t *testing.T) {
	t.Parallel()
	svc := profile.NewService(&stubRepo{}, nil)
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")

	_, err := svc.Upsert(context.Background(), uuid.New(), profile.UpdateProfileRequest{
		GoalTargetDate: &yesterday,
	})
	assert.ErrorIs(t, err, profile.ErrInvalidTargetDate)

	bad := "14-12-2026"
	_, err = svc.Upsert(context.Background(), uuid.New(), profile.UpdateProfileRequest{
		GoalTargetDate: &bad,
	})
	assert.ErrorIs(t, err, profile.ErrInvalidTargetDate)
}

func intptr(i int) *int { return &i }
