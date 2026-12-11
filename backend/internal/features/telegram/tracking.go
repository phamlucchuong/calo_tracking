package telegram

import (
	"context"
	"strconv"
	"strings"
	"time"

	"chuongpl/calo-tracking/internal/features/body"
	"chuongpl/calo-tracking/internal/features/nutrition"
)

// tracking.go: lệnh ghi nhận nhanh qua bot — /can, /an, /homnay.
// Không có lệnh cấu hình thực đơn ở đây (ngoài phạm vi P3).

// vnZone cố định +7 để suy bữa ăn theo giờ VN, không phụ thuộc tzdata.
var vnZone = time.FixedZone("ICT", 7*3600)

// logWeight ghi cân nặng: /can <kg>. Ví dụ: /can 70.5
func (s *service) logWeight(ctx context.Context, client BotClient, chatID, telegramID int64, args []string) error {
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	if s.body == nil {
		return client.SendMessage(ctx, chatID, "Tính năng ghi cân nặng chưa khả dụng.")
	}
	if len(args) == 0 {
		return client.SendMessage(ctx, chatID, "Dùng: /can <kg>. Ví dụ: /can 70.5")
	}
	w, err := strconv.ParseFloat(strings.ReplaceAll(args[0], ",", "."), 64)
	if err != nil || w < 20 || w > 300 {
		return client.SendMessage(ctx, chatID, "Cân nặng chưa hợp lệ (20-300kg). Dùng: /can <kg>. Ví dụ: /can 70.5")
	}

	src := body.SourceTelegram
	m, err := s.body.Log(ctx, userID, body.LogMeasurementRequest{WeightKg: w, Source: &src})
	if err != nil {
		return err
	}
	msg := "Đã ghi cân nặng " + fmtNum(m.WeightKg) + " kg."
	if m.BMI != nil {
		msg += " (BMI " + fmtNum(*m.BMI) + ")"
	}
	return client.SendMessage(ctx, chatID, msg)
}

// splitQty tách số lượng ở cuối: "/an phở bò 2" → ("phở bò", 2).
func splitQty(text string) (string, float64) {
	fields := strings.Fields(text)
	if len(fields) < 2 {
		return text, 1
	}
	qty, err := strconv.ParseFloat(strings.ReplaceAll(fields[len(fields)-1], ",", "."), 64)
	if err != nil || qty <= 0 || qty > 20 {
		return text, 1
	}
	return strings.Join(fields[:len(fields)-1], " "), qty
}

// mealTypeByHour suy bữa theo giờ VN: sáng 5-10h, trưa 10-14h, tối 17-21h,
// còn lại là bữa phụ.
func mealTypeByHour(t time.Time) string {
	h := t.In(vnZone).Hour()
	switch {
	case h >= 5 && h < 10:
		return nutrition.MealBreakfast
	case h >= 10 && h < 14:
		return nutrition.MealLunch
	case h >= 17 && h < 21:
		return nutrition.MealDinner
	default:
		return nutrition.MealSnack
	}
}

func mealLabel(mealType string) string {
	switch mealType {
	case nutrition.MealBreakfast:
		return "sáng"
	case nutrition.MealLunch:
		return "trưa"
	case nutrition.MealDinner:
		return "tối"
	default:
		return "phụ"
	}
}

// logMeal ghi một món: /an <tên món> [số lượng]. Ví dụ: /an phở bò 1
func (s *service) logMeal(ctx context.Context, client BotClient, chatID, telegramID int64, args []string) error {
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	if s.meals == nil {
		return client.SendMessage(ctx, chatID, "Tính năng ghi món ăn chưa khả dụng.")
	}
	query, qty := splitQty(strings.Join(args, " "))
	if strings.TrimSpace(query) == "" {
		return client.SendMessage(ctx, chatID, "Dùng: /an <tên món> [số lượng]. Ví dụ: /an phở bò 1")
	}

	foods, err := s.meals.ListFoods(ctx, userID, query, 3)
	if err != nil {
		return err
	}
	if len(foods) == 0 {
		return client.SendMessage(ctx, chatID, "Không tìm thấy món \""+query+"\" trong từ điển. Vào app thêm món custom rồi thử lại nhé.")
	}
	f := foods[0]
	mealType := mealTypeByHour(time.Now())
	m, err := s.meals.LogMeal(ctx, userID, nutrition.LogMealRequest{
		FoodID:   &f.ID,
		Quantity: qty,
		MealType: mealType,
	})
	if err != nil {
		return err
	}
	msg := "Đã ghi " + fmtNum(qty) + " " + f.ServingDesc + " " + m.Name +
		" (~" + fmtNum(m.Kcal) + " kcal) vào bữa " + mealLabel(mealType) + "."
	return client.SendMessage(ctx, chatID, msg)
}

// todaySummary báo cáo nhanh trong ngày: /homnay
func (s *service) todaySummary(ctx context.Context, client BotClient, chatID, telegramID int64) error {
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	if s.meals == nil {
		return client.SendMessage(ctx, chatID, "Tính năng báo cáo chưa khả dụng.")
	}

	sum, err := s.meals.Summary(ctx, userID, time.Now().UTC())
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("Hôm nay (" + sum.Date + "):\n")
	b.WriteString("Calo: " + fmtNum(sum.Kcal) + "/" + fmtNum(sum.Targets.KcalTarget) +
		" kcal (còn " + fmtNum(sum.RemainKcal) + ")\n")
	b.WriteString("Đạm " + fmtNum(sum.ProteinG) + "/" + fmtNum(sum.Targets.ProteinG) + "g" +
		" • Bột " + fmtNum(sum.CarbG) + "/" + fmtNum(sum.Targets.CarbG) + "g" +
		" • Béo " + fmtNum(sum.FatG) + "/" + fmtNum(sum.Targets.FatG) + "g\n")
	b.WriteString("Nước: " + strconv.Itoa(sum.WaterMl) + "/" + strconv.Itoa(sum.Targets.WaterMlTarget) + " ml")
	if sum.WeightKg != nil {
		b.WriteString("\nCân mới nhất: " + fmtNum(*sum.WeightKg) + " kg")
	}
	return client.SendMessage(ctx, chatID, b.String())
}

// fmtNum in số gọn: 70.5 → "70.5", 2000 → "2000".
func fmtNum(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
