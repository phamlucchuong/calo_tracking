package pkg_test

import (
	"testing"
	"time"

	"chuongpl/calo-tracking/internal/pkg"

	"github.com/stretchr/testify/assert"
)

func TestCalcAge(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)

	assert.Equal(t, 30, pkg.CalcAge(time.Date(1996, 6, 1, 0, 0, 0, 0, time.UTC), now))
	assert.Equal(t, 29, pkg.CalcAge(time.Date(1996, 12, 10, 0, 0, 0, 0, time.UTC), now))
	assert.Equal(t, 0, pkg.CalcAge(time.Time{}, now))
	assert.Equal(t, 0, pkg.CalcAge(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), now))
}

func TestBMR_MifflinStJeor(t *testing.T) {
	t.Parallel()

	// Nam 70kg/175cm/30 tuổi: 10*70 + 6.25*175 - 5*30 + 5 = 1648.75
	assert.InDelta(t, 1648.8, pkg.BMR(70, 175, 30, true), 0.05)
	// Nữ 60kg/165cm/30 tuổi: 10*60 + 6.25*165 - 5*30 - 161 = 1320.25
	assert.InDelta(t, 1320.3, pkg.BMR(60, 165, 30, false), 0.05)

	assert.InDelta(t, 1648.8, pkg.BMRBySex(70, 175, 30, "male"), 0.05)
	assert.InDelta(t, 1320.3, pkg.BMRBySex(60, 165, 30, "female"), 0.05)
	// Sex lạ → tính như female (an toàn, không phình calo).
	assert.InDelta(t, 1320.3, pkg.BMRBySex(60, 165, 30, "other"), 0.05)
}

func TestActivityFactor(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 1.2, pkg.ActivityFactor("sedentary"))
	assert.Equal(t, 1.375, pkg.ActivityFactor("light"))
	assert.Equal(t, 1.55, pkg.ActivityFactor("moderate"))
	assert.Equal(t, 1.725, pkg.ActivityFactor("active"))
	assert.Equal(t, 1.9, pkg.ActivityFactor("very_active"))
	assert.Equal(t, 1.55, pkg.ActivityFactor("unknown"))
}

func TestTDEE(t *testing.T) {
	t.Parallel()

	assert.InDelta(t, 1648.8*1.55, pkg.TDEE(1648.8, "moderate"), 0.1)
}

func TestCalorieTarget(t *testing.T) {
	t.Parallel()

	tdee := 2500.0
	// weekly 0.5 → deficit/surplus 550, nằm trong clamp.
	assert.InDelta(t, 1950, pkg.CalorieTarget(tdee, "cut", 0.5), 0.1)
	assert.InDelta(t, 2500, pkg.CalorieTarget(tdee, "maintain", 0.5), 0.1)
	// bulk surplus 550 bị clamp về 500.
	assert.InDelta(t, 3000, pkg.CalorieTarget(tdee, "bulk", 0.5), 0.1)
	// weekly <= 0 → dùng 0.5.
	assert.InDelta(t, 1950, pkg.CalorieTarget(tdee, "cut", 0), 0.1)
	// deficit lớn bị clamp 750.
	assert.InDelta(t, 1750, pkg.CalorieTarget(tdee, "cut", 1.0), 0.1)
}

func TestMacroTargets(t *testing.T) {
	t.Parallel()

	p, f, c := pkg.MacroTargets(70, 1950, "cut")
	assert.InDelta(t, 140, p, 0.1)         // 70 * 2.0
	assert.InDelta(t, 1950*0.25/9, f, 0.1) // fat 25%
	assert.InDelta(t, (1950-140*4-f*9)/4, c, 0.1)

	p, _, _ = pkg.MacroTargets(70, 2500, "bulk")
	assert.InDelta(t, 126, p, 0.1) // 70 * 1.8
}

func TestBMI(t *testing.T) {
	t.Parallel()

	assert.InDelta(t, 22.9, pkg.BMI(70, 175), 0.1)
	assert.Equal(t, 0.0, pkg.BMI(0, 175))
	assert.Equal(t, 0.0, pkg.BMI(70, 0))
}

func TestCalorieTargetNewGoals(t *testing.T) {
	t.Parallel()

	tdee := 2500.0
	// Giảm cân thường: deficit 550 nhưng clamp 600.
	assert.InDelta(t, 1950, pkg.CalorieTarget(tdee, pkg.GoalLoseWeight, 0.5), 0.1)
	// Tăng cân thường: surplus 550 clamp 400.
	assert.InDelta(t, 2900, pkg.CalorieTarget(tdee, pkg.GoalGain, 0.5), 0.1)
	// Giảm cân mạnh bị kẹp ở 600.
	assert.InDelta(t, 1900, pkg.CalorieTarget(tdee, pkg.GoalLoseWeight, 1.0), 0.1)

	p, _, _ := pkg.MacroTargets(70, 1950, pkg.GoalLoseWeight)
	assert.InDelta(t, 140, p, 0.1)
	p, _, _ = pkg.MacroTargets(70, 2900, pkg.GoalGain)
	assert.InDelta(t, 126, p, 0.1)
}

func TestEstimateBodyFatNavy(t *testing.T) {
	t.Parallel()

	bf, ok := pkg.EstimateBodyFatNavy(pkg.SexMale, 175, 37, 85, 0)
	assert.True(t, ok)
	assert.InDelta(t, 17.7, bf, 0.2)

	bf, ok = pkg.EstimateBodyFatNavy(pkg.SexFemale, 165, 32, 70, 95)
	assert.True(t, ok)
	assert.InDelta(t, 24.9, bf, 0.2)

	// Nam: bụng <= cổ → không tính được.
	_, ok = pkg.EstimateBodyFatNavy(pkg.SexMale, 175, 40, 38, 0)
	assert.False(t, ok)
	// Nữ thiếu hông → không tính được.
	_, ok = pkg.EstimateBodyFatNavy(pkg.SexFemale, 165, 32, 70, 0)
	assert.False(t, ok)
}

func TestBodyCompositionDerived(t *testing.T) {
	t.Parallel()

	assert.InDelta(t, 57.6, pkg.LeanMassKg(70, 17.7), 0.1)
	assert.InDelta(t, 0.49, pkg.WaistHeightRatio(85, 175), 0.01)
	assert.InDelta(t, 0.89, pkg.WaistHipRatio(85, 95), 0.01)
	assert.InDelta(t, 18.8, pkg.FFMI(57.6, 175), 0.15)
	assert.InDelta(t, 19.1, pkg.NormalizedFFMI(18.8, 175), 0.15)
}
