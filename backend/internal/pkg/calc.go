package pkg

import (
	"math"
	"time"
)

// Body-calc dùng chung cho profile/nutrition/body.
// Công thức: BMR Mifflin-St Jeor, TDEE = BMR * hệ số vận động,
// calo mục tiêu suy từ weekly_rate (7700 kcal ~ 1kg).

const (
	SexMale   = "male"
	SexFemale = "female"
	SexOther  = "other"

	ActivitySedentary = "sedentary"
	ActivityLight     = "light"
	ActivityModerate  = "moderate"
	ActivityActive    = "active"
	ActivityVeryActiv = "very_active"

	GoalLoseWeight = "lose_weight"
	GoalCut        = "cut"
	GoalMaintain   = "maintain"
	GoalGain       = "gain"
	GoalBulk       = "bulk"

	GoalModeWeightOnly = "weight_only"
	GoalModeTraining   = "training"
)

// CalcAge tính tuổi tròn theo ngày sinh và mốc now (UTC).
func CalcAge(birthdate, now time.Time) int {
	if birthdate.IsZero() || birthdate.After(now) {
		return 0
	}
	age := now.Year() - birthdate.Year()
	if now.YearDay() < birthdate.YearDay() {
		// YearDay lệch năm nhuận — so sánh tháng/ngày cho chắc.
		if now.Month() < birthdate.Month() ||
			(now.Month() == birthdate.Month() && now.Day() < birthdate.Day()) {
			age--
		}
	}
	if age < 0 {
		return 0
	}
	return age
}

// BMR tính theo Mifflin-St Jeor. isMale=true cộng 5, ngược lại trừ 161.
func BMR(weightKg, heightCm float64, age int, isMale bool) float64 {
	s := -161.0
	if isMale {
		s = 5.0
	}
	return round1(10*weightKg + 6.25*heightCm - 5*float64(age) + s)
}

// BMRBySex wrapper nhận sex dạng string ("male"/"female"/khác → tính như female).
func BMRBySex(weightKg, heightCm float64, age int, sex string) float64 {
	return BMR(weightKg, heightCm, age, sex == SexMale)
}

// ActivityFactor trả hệ số vận động, fallback về moderate khi lạ.
func ActivityFactor(level string) float64 {
	switch level {
	case ActivitySedentary:
		return 1.2
	case ActivityLight:
		return 1.375
	case ActivityModerate:
		return 1.55
	case ActivityActive:
		return 1.725
	case ActivityVeryActiv:
		return 1.9
	default:
		return 1.55
	}
}

// TDEE = BMR * hệ số vận động.
func TDEE(bmr float64, activityLevel string) float64 {
	return round1(bmr * ActivityFactor(activityLevel))
}

// CalorieTarget suy calo mục tiêu từ TDEE + goal + tốc độ tăng/giảm (kg/tuần).
// weeklyRate <= 0 thì dùng 0.5 mặc định.
func CalorieTarget(tdee float64, goal string, weeklyRate float64) float64 {
	if weeklyRate <= 0 {
		weeklyRate = 0.5
	}
	switch goal {
	case GoalLoseWeight:
		deficit := weeklyRate * 1100
		deficit = clamp(deficit, 250, 600)
		return round1(tdee - deficit)
	case GoalCut:
		deficit := weeklyRate * 1100
		deficit = clamp(deficit, 250, 750)
		return round1(tdee - deficit)
	case GoalGain:
		surplus := weeklyRate * 1100
		surplus = clamp(surplus, 250, 400)
		return round1(tdee + surplus)
	case GoalBulk:
		surplus := weeklyRate * 1100
		surplus = clamp(surplus, 250, 500)
		return round1(tdee + surplus)
	default:
		return round1(tdee)
	}
}

// MacroTargets chia macro từ cân nặng + calo mục tiêu.
// protein: cut 2.0 / bulk 1.8 / maintain 1.6 (g/kg), fat 25% kcal, carb phần còn lại.
func MacroTargets(weightKg, calorieTarget float64, goal string) (proteinG, fatG, carbG float64) {
	var perKg float64
	switch goal {
	case GoalLoseWeight, GoalCut:
		perKg = 2.0
	case GoalGain, GoalBulk:
		perKg = 1.8
	default:
		perKg = 1.6
	}

	if weightKg > 0 {
		proteinG = weightKg * perKg
	} else {
		proteinG = calorieTarget * 0.2 / 4
	}
	fatG = calorieTarget * 0.25 / 9
	carbG = (calorieTarget - proteinG*4 - fatG*9) / 4
	if carbG < 0 {
		carbG = 0
	}
	return round1(proteinG), round1(fatG), round1(carbG)
}

// BMI = cân (kg) / cao (m)^2. Trả 0 khi đầu vào không hợp lệ.
func BMI(weightKg, heightCm float64) float64 {
	if weightKg <= 0 || heightCm <= 0 {
		return 0
	}
	h := heightCm / 100
	return round1(weightKg / (h * h))
}

// EstimateBodyFatNavy ước lượng % mỡ bằng công thức US Navy (vòng cổ/bụng/
// hông + chiều cao). trả ok=false khi thiếu số đo hoặc kết quả vô lý (ngoài
// 2-70%). sex "male" dùng công thức nam, còn lại dùng công thức nữ.
func EstimateBodyFatNavy(sex string, heightCm, neckCm, waistCm, hipCm float64) (float64, bool) {
	if heightCm <= 0 || neckCm <= 0 || waistCm <= 0 {
		return 0, false
	}
	var bf float64
	if sex == SexMale {
		if waistCm <= neckCm {
			return 0, false
		}
		denom := 1.0324 - 0.19077*math.Log10(waistCm-neckCm) + 0.15456*math.Log10(heightCm)
		if denom == 0 {
			return 0, false
		}
		bf = 495/denom - 450
	} else {
		if hipCm <= 0 || waistCm+hipCm <= neckCm {
			return 0, false
		}
		denom := 1.29579 - 0.35004*math.Log10(waistCm+hipCm-neckCm) + 0.22100*math.Log10(heightCm)
		if denom == 0 {
			return 0, false
		}
		bf = 495/denom - 450
	}
	if bf < 2 || bf > 70 {
		return 0, false
	}
	return round1(bf), true
}

// LeanMassKg = cân nặng * (1 - %mỡ/100).
func LeanMassKg(weightKg, bodyFatPct float64) float64 {
	if weightKg <= 0 || bodyFatPct < 0 || bodyFatPct >= 100 {
		return 0
	}
	return round1(weightKg * (1 - bodyFatPct/100))
}

// WaistHeightRatio = vòng bụng / chiều cao (ngưỡng tham khảo < 0.5).
func WaistHeightRatio(waistCm, heightCm float64) float64 {
	if waistCm <= 0 || heightCm <= 0 {
		return 0
	}
	return round2(waistCm / heightCm)
}

// WaistHipRatio = vòng bụng / vòng hông.
func WaistHipRatio(waistCm, hipCm float64) float64 {
	if waistCm <= 0 || hipCm <= 0 {
		return 0
	}
	return round2(waistCm / hipCm)
}

// FFMI (Fat-Free Mass Index) = khối nạc / chiều cao(m)^2.
func FFMI(leanMassKg, heightCm float64) float64 {
	if leanMassKg <= 0 || heightCm <= 0 {
		return 0
	}
	h := heightCm / 100
	return round1(leanMassKg / (h * h))
}

// NormalizedFFMI chuẩn hoá FFMI về chiều cao 1.8m để so sánh giữa các chiều
// cao khác nhau.
func NormalizedFFMI(ffmi, heightCm float64) float64 {
	if ffmi <= 0 || heightCm <= 0 {
		return 0
	}
	h := heightCm / 100
	return round1(ffmi + 6.1*(1.8-h))
}

func clamp(v, min, max float64) float64 {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
