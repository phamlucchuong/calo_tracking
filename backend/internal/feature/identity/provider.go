package identity

// Provider là nền tảng bên ngoài sở hữu external_user_id.
// Thêm provider mới (vd. "zalo", "messenger") chỉ cần thêm const + extractor
// ở middleware, không đổi schema.
type Provider string

const (
	ProviderTelegram Provider = "telegram"
)

func (p Provider) String() string { return string(p) }
