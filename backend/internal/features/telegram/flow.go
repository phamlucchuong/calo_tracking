package telegram

// flow.go: quản lý turn của các tool nhiều bước (signup, login, đổi thông
// tin, cập nhật hồ sơ).
//
// Quy ước:
//   - Turn = bước hiện tại (1-based), mỗi bước một lần nhập.
//   - Nhập sai validate → tăng Fails và hỏi lại; tối đa flowMaxAttempts lần
//     liên tiếp thì dẹp phiên (clear state).
//   - Lỗi từ server (auth/db) → dẹp phiên ngay, không đếm vào Fails.
//   - Người dùng muốn thoát: keyword rõ ràng thoát ngay; còn lại khi input
//     fail validate sẽ hỏi LLM (Assistant.WantsToExit) xem có phải ý thoát
//     không rồi mới tính là một lần fail.
//   - Tool read-only (log_weight/log_meal/log_water/daily_report/chat) không
//     mở flow: agent xử lý và trả lời trong đúng 1 turn.

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"chuongpl/calo-tracking/internal/features/profile"
	"chuongpl/calo-tracking/internal/pkg"
)

const flowMaxAttempts = 3

// --- Prompt theo bước ----------------------------------------------------

func signupPrompt(st flowState) string {
	switch st.Step {
	case "name":
		return "Bước 1/3: Tạo tài khoản mới — nhập tên hiển thị, đừng có để trống, thằng em:"
	case "email":
		return "Bước 2/3: Nhập email đăng ký, bịa là bố m chửi:"
	default:
		return "Bước 3/3: Nhập password (ít nhất 8 ký tự), đừng có dùng 12345678:"
	}
}

func loginPrompt(st flowState) string {
	if st.Step == "username" {
		return "Bước 1/2: Nhập username (email đăng ký) đi, đừng có bịa:"
	}
	return "Bước 2/2: Nhập password. Bố m đéo nhìn trộm đâu, gõ đi:"
}

func changeUsernamePrompt(flowState) string {
	return "Bước 1/1: Nhập tên hiển thị mới, nghĩ kỹ rồi gõ, con vợ:"
}
func changeEmailPrompt(flowState) string {
	return "Bước 1/1: Nhập email mới, đừng có bịa, nhóc ác:"
}
func changePasswordPrompt(st flowState) string {
	if st.Step == "current" {
		return "Bước 1/2: Nhập mật khẩu hiện tại, bố m kiểm tra đấy:"
	}
	return "Bước 2/2: Nhập mật khẩu mới (ít nhất 8 ký tự), đừng có lười:"
}

func profilePrompt(st flowState) string {
	switch st.Step {
	case "sex":
		return "Bước 1/4: Nhập giới tính (nam/nữ/khác), đừng có ú ớ:"
	case "birthdate":
		return "Bước 2/4: Nhập ngày sinh (YYYY-MM-DD), bịa là sai đấy:"
	case "weight":
		return "Bước 3/4: Nhập cân nặng (kg, 20-300), đừng có xạo, thằng em:"
	default:
		return "Bước 4/4: Nhập chiều cao (cm, 100-250), đừng có khai khống, nhóc ác:"
	}
}

// --- Turn helpers --------------------------------------------------------

// advanceFlow lưu bước kế tiếp, reset số lần fail và gửi prompt của bước đó.
func (s *service) advanceFlow(ctx context.Context, client BotClient, chatID int64, st flowState, prompt string) error {
	st.Fails = 0
	if err := s.setFlowState(ctx, chatID, st); err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, prompt)
}

// failFlow tính một lần nhập sai validate: hỏi lại kèm số lần đã sai, hoặc
// dẹp phiên khi chạm flowMaxAttempts.
func (s *service) failFlow(ctx context.Context, client BotClient, chatID int64, st flowState, prompt string) error {
	st.Fails++
	if st.Fails >= flowMaxAttempts {
		_ = s.clearFlowState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Sai "+strconv.Itoa(flowMaxAttempts)+" lần rồi, bố m dẹp phiên này. Muốn làm lại thì gõ /help rồi nhắn tử tế, mày cút.")
	}
	if err := s.setFlowState(ctx, chatID, st); err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, "Sai rồi ("+strconv.Itoa(st.Fails)+"/"+strconv.Itoa(flowMaxAttempts)+"). Nhập lại tử tế: "+prompt)
}

// abortFlow dẹp phiên khi user muốn thoát.
func (s *service) abortFlow(ctx context.Context, client BotClient, chatID int64) error {
	_ = s.clearFlowState(ctx, chatID)
	return client.SendMessage(ctx, chatID, "Ừ thôi, bố m dẹp. Khi nào muốn làm lại thì gõ /help rồi nhắn tử tế, mày cút.")
}

// invalidTurn xử lý một lượt nhập sai validate: nếu agent đọc ra ý định
// thoát thì abort, ngược lại tính một lần fail (retry tối đa 3).
func (s *service) invalidTurn(ctx context.Context, client BotClient, chatID, telegramID int64, st flowState, prompt, text string) error {
	if s.flowWantsExit(ctx, telegramID, st, prompt, text) {
		return s.abortFlow(ctx, client, chatID)
	}
	return s.failFlow(ctx, client, chatID, st, prompt)
}

var flowExitTokens = map[string]bool{
	"hủy": true, "huỷ": true, "thoát": true, "thoat": true, "dừng": true, "dung": true,
	"thôi": true, "thoi": true, "cancel": true, "exit": true, "quit": true, "stop": true, "khoan": true,
}

var flowExitPhrases = []string{
	"không muốn", "khong muon", "ko muốn", "không làm", "ko làm", "đéo làm", "deo lam",
	"không đổi nữa", "khong doi nua", "không nhập nữa", "thôi bỏ", "thoi bo",
}

// flowExitKeyword nhận diện câu thoát ngắn, rõ ràng — khỏi tốn một lượt LLM.
func flowExitKeyword(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "" {
		return false
	}
	normalized := strings.NewReplacer(",", " ", ".", " ", "!", " ", "?", " ", ";", " ", "…", " ").Replace(t)
	for _, phrase := range flowExitPhrases {
		if strings.Contains(normalized, phrase) {
			return true
		}
	}
	for _, tok := range strings.Fields(normalized) {
		if flowExitTokens[tok] {
			return true
		}
	}
	return false
}

// flowWantsExit để agent đọc nội dung tin nhắn và quyết định user có muốn
// thoát tool đang chạy không. Keyword check trước; LLM chỉ gọi khi cần.
func (s *service) flowWantsExit(ctx context.Context, telegramID int64, st flowState, prompt, text string) bool {
	if flowExitKeyword(text) {
		return true
	}
	if s.assistant == nil {
		return false
	}
	sessionID := "tg:" + strconv.FormatInt(telegramID, 10)
	exit, err := s.assistant.WantsToExit(ctx, sessionID, st.Flow, prompt, text)
	if err != nil {
		s.log.Warn("flow exit check failed", slog.String("error", err.Error()))
		return false
	}
	return exit
}

// --- Profile flow --------------------------------------------------------

// profileNextStep chọn bước cho field đầu tiên còn thiếu.
func profileNextStep(st flowState) flowState {
	switch {
	case st.Sex == "":
		st.Step, st.Turn = "sex", 1
	case st.Birthdate == "":
		st.Step, st.Turn = "birthdate", 2
	case st.WeightKg == nil:
		st.Step, st.Turn = "weight", 3
	default:
		st.Step, st.Turn = "height", 4
	}
	return st
}

func parseSex(text string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "nam", "male", "m", "trai", "boy":
		return "male", true
	case "nữ", "nu", "female", "f", "gái", "gai", "girl":
		return "female", true
	case "khác", "khac", "other", "o":
		return "other", true
	}
	return "", false
}

func parseBirthdate(text string) (string, error) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(text))
	if err != nil {
		return "", errors.New("invalid birthdate format")
	}
	now := time.Now().UTC()
	if t.After(now) {
		return "", errors.New("birthdate in the future")
	}
	age := pkg.CalcAge(t, now)
	if age < 10 || age > 100 {
		return "", errors.New("birthdate age out of range")
	}
	return t.Format("2006-01-02"), nil
}

func parseFloatRange(text string, min, max float64) (float64, bool) {
	v, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(text), ",", "."), 64)
	if err != nil || v < min || v > max {
		return 0, false
	}
	return v, true
}

// handleProfileStep xử lý từng turn của flow cập nhật hồ sơ.
func (s *service) handleProfileStep(ctx context.Context, client BotClient, chatID, telegramID int64, text string, st flowState) error {
	if s.profiles == nil {
		_ = s.clearFlowState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Tính năng hồ sơ đéo khả dụng, thử lại sau.")
	}
	prompt := profilePrompt(st)
	switch st.Step {
	case "sex":
		sex, ok := parseSex(text)
		if !ok {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		st.Sex = sex
		st.Step, st.Turn = "birthdate", 2
		return s.advanceFlow(ctx, client, chatID, st, profilePrompt(st))
	case "birthdate":
		bd, err := parseBirthdate(text)
		if err != nil {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		st.Birthdate = bd
		st.Step, st.Turn = "weight", 3
		return s.advanceFlow(ctx, client, chatID, st, profilePrompt(st))
	case "weight":
		w, ok := parseFloatRange(text, 20, 300)
		if !ok {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		st.WeightKg = &w
		st.Step, st.Turn = "height", 4
		return s.advanceFlow(ctx, client, chatID, st, profilePrompt(st))
	case "height":
		h, ok := parseFloatRange(text, 100, 250)
		if !ok {
			return s.invalidTurn(ctx, client, chatID, telegramID, st, prompt, text)
		}
		st.HeightCm = &h
		_ = s.clearFlowState(ctx, chatID)
		return s.applyProfile(ctx, client, chatID, telegramID, st)
	default:
		_ = s.clearFlowState(ctx, chatID)
		return client.SendMessage(ctx, chatID, "Phiên cập nhật hồ sơ hết hạn rồi. Gõ /help rồi làm lại từ đầu, con vợ.")
	}
}

// applyProfile ghi hồ sơ đã thu đủ 4 field rồi trả kết quả kèm mục tiêu.
func (s *service) applyProfile(ctx context.Context, client BotClient, chatID, telegramID int64, st flowState) error {
	userID, ok, err := s.requireActiveLinked(ctx, client, chatID, telegramID)
	if err != nil || !ok {
		return err
	}
	req := profile.UpdateProfileRequest{
		Sex:       &st.Sex,
		Birthdate: &st.Birthdate,
		WeightKg:  st.WeightKg,
		HeightCm:  st.HeightCm,
	}
	p, err := s.profiles.Upsert(ctx, userID, req)
	if err != nil {
		if errors.Is(err, profile.ErrInvalidBirthdate) {
			return client.SendMessage(ctx, chatID, "Ngày sinh đéo hợp lệ, gõ /help rồi làm lại từ đầu, nhóc ác.")
		}
		s.log.Error("telegram profile upsert failed", slog.String("error", err.Error()))
		return client.SendMessage(ctx, chatID, "Cập nhật hồ sơ thất bại: lỗi hệ thống, thử lại sau. Đéo phải tại mày, đừng có khóc.")
	}
	return client.SendMessage(ctx, chatID, profileReply(p, st))
}

func profileReply(p *profile.ProfileResponse, st flowState) string {
	var b strings.Builder
	b.WriteString("Cập nhật hồ sơ xong: ")
	b.WriteString(sexLabel(st.Sex) + ", sinh " + st.Birthdate + ", ")
	if st.WeightKg != nil {
		b.WriteString(fmtNum(*st.WeightKg) + "kg, ")
	}
	if st.HeightCm != nil {
		b.WriteString(fmtNum(*st.HeightCm) + "cm.")
	}
	if p != nil && p.Targets != nil {
		b.WriteString("\nMục tiêu: " + fmtNum(p.Targets.CalorieTarget) + " kcal/ngày (đạm " +
			fmtNum(p.Targets.ProteinG) + "g, bột " + fmtNum(p.Targets.CarbG) + "g, béo " +
			fmtNum(p.Targets.FatG) + "g).")
	}
	b.WriteString(" Đấy, thế mới ngoan, thằng em.")
	return b.String()
}

func sexLabel(sex string) string {
	switch sex {
	case "male":
		return "nam"
	case "female":
		return "nữ"
	default:
		return "khác"
	}
}
