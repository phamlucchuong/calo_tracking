# Plan Backend Calo Tracking: Profile + Body + Dinh dưỡng

> Ngày tạo: 09/12/2026
> Phạm vi: backend Go (`backend/internal/features/*`), Postgres + Redis hiện có.
> Mục tiêu: hồ sơ user, cân nặng / chiều cao / BMI / TDEE, chỉ số cơ bản, dinh dưỡng đủ để theo dõi tập luyện.

## 1. Định hướng nghiệp vụ

Khảo sát nhanh MyFitnessPal / MacroFactor / Cronometer, nghiệp vụ lõi của app dinh dưỡng + thể hình gồm 4 vòng lặp:

1. **Hồ sơ → tính nhu cầu:** giới tính, tuổi, chiều cao, cân nặng, mức vận động, mục tiêu (giảm/giữ/tăng) → ra `BMR/TDEE/Calo mục tiêu/Macro mục tiêu`.
2. **Log hằng ngày:** cân nặng, bữa ăn, nước → so với target.
3. **Theo dõi tiến trình:** biểu đồ cân, BMI, % mỡ, calo trung bình 7/30 ngày.
4. **Điều chỉnh:** đổi mục tiêu / mức vận động → recalc target.

App chú trọng **vòng 1-3 ở mức cơ bản**, không làm workout plan chi tiết, không barcode/AI nhận diện món lúc đầu. Workout chỉ thể hiện qua `activity_level`, chưa cần bảng `workouts`.

Nguyên tắc giữ từ base:

- Code mới vào `backend/internal/features/<name>` (số nhiều). Identity giữ ở `feature/` (số ít).
- Handler dùng `pkg.JSONOK/JSONList/JSONCreated/JSONError`, không `c.JSON` trực tiếp.
- Auth qua `auth.JWTAuth`, migration nối tiếp từ `5_...`.
- Echo v5: `func(c *echo.Context) error`.

## 2. Thiết kế domain (3 features)

### Feature A: `profile` — hồ sơ tĩnh + mục tiêu

Bảng `user_profiles` (1-1 với `users`):

```text
user_id PK/FK, sex [male/female/other], birthdate date,
height_cm decimal (chiều cao hiện tại),
activity_level [sedentary/light/moderate/active/very_active],
goal_type [cut/maintain/bulk],
target_weight_kg, weekly_rate_kg (0.25/0.5/0.75/1.0),
onboarded_at
```

Logic:

- `age = today - birthdate`.
- `BMR` = Mifflin-St Jeor: `10*w + 6.25*h - 5*age + (5 | -161)`.
- `TDEE = BMR * factor`: 1.2 / 1.375 / 1.55 / 1.725 / 1.9.
- `calo_target = TDEE + delta`: cut `-500~750`, maintain `0`, bulk `+250~350`, clamp theo `weekly_rate_kg` (7700 kcal ~ 1kg).
- Macro mặc định: protein `2.0g/kg (cut) - 1.6g/kg (maintain/bulk)`, fat `25% kcal`, carb = còn lại. Cho phép user override.
- Mỗi lần `PUT /profiles/me` thay đổi cân/cao/tuổi/vận động/mục tiêu → recalc `daily_targets` từ hôm nay trở đi.

### Feature B: `body` — chỉ số theo thời gian

Bảng `body_measurements`:

```text
id, user_id, measured_at timestamptz (bắt buộc, để vẽ chart),
weight_kg not null,
height_cm nullable (override nếu khác profile, để tính BMI lịch sử đúng),
body_fat_pct, muscle_kg,
waist_cm, chest_cm, hip_cm,
source [manual/telegram/import],
note, bmi_snapshot
```

Logic:

- `BMI = weight / (height_m^2)`. Height lấy `row.height_cm ?? profile.height_cm`.
- Không cho log tương lai quá 1 ngày, cho phép backfill quá khứ.
- API: `POST /body/measurements`, `GET /body/measurements?from&to&limit`, `GET /body/latest`, `GET /body/trend?days=7/30/90` (trả min/max/avg/change + điểm chart).
- Cân là metric bắt buộc, còn lại optional — đúng tinh thần "chỉ số cơ bản đủ theo dõi tập luyện".

Mở rộng Telegram sau này: `/can 70.5` → insert row `source=telegram`.

### Feature C: `nutrition` — food + meal log + nước + target/ngày

4 bảng:

**1. `foods` (từ điển món):**

```text
id, user_id nullable (null = món hệ thống),
name, brand, serving_size, serving_unit [g/ml/pcs],
kcal, protein_g, carb_g, fat_g, fiber_g, sugar_g, sodium_mg (per serving),
is_public, created_by
```

V1 chỉ cần món hệ thống seed tay + món custom của user, chưa cần duyệt công khai.

**2. `meal_logs` (nhật ký ăn):**

```text
id, user_id, food_id nullable,
custom_name, quantity, unit,
meal_type [breakfast/lunch/dinner/snack],
eaten_at (suy ra log_date),
kcal, protein_g, carb_g, fat_g (snapshot denormalize lúc log)
```

**3. `water_logs`:** `id, user_id, amount_ml, logged_at`.

**4. `daily_targets`:** `user_id, date unique, kcal_target, protein/carb/fat_target, water_ml_target, generated_from`.

Logic:

- Quick-add cho phép log không cần `food_id` (ví dụ "cơm 2 chén ~ 400 kcal").
- `GET /nutrition/summary?date=YYYY-MM-DD` trả: `consumed vs target vs remaining + water + weight hôm đó`. Đây là API dashboard chính.
- Khi mở app ngày mới chưa có `daily_targets` thì auto clone từ profile hiện tại (chưa cần cron ở P1).

## 3. API Plan (prefix `/api/v1`)

```text
/profiles/me        GET, PUT
/body/measurements  GET, POST, DELETE /:id
/body/latest        GET
/body/trend         GET
/nutrition/foods    GET (search), POST, PUT /:id
/nutrition/meals    GET ?date=, POST, DELETE /:id
/nutrition/water    GET ?date=, POST
/nutrition/targets  GET ?date=, PUT (override tay)
/nutrition/summary  GET ?date=
```

Tất cả sau `JWTAuth`. Telegram webhook bổ sung lệnh `/an`, `/uong`, `/can`, `/homnay` gọi lại service của 3 feature trên.

## 4. Thứ tự triển khai (4 phase)

**P0 — Profile + tính TDEE:**

- migration `5_user_profiles`, `features/profile` (model/repo/service/handler/dto) + lib `pkg/calc` (bmr/tdee/macro/bmi).
- Test công thức Mifflin + factor.

**P1 — Body measurements + trend:**

- migration `6_body_measurements`, `features/body`.
- Bắt buộc `measured_at`, validate range cân 20-300kg, mỡ 2-70%.
- API latest + trend để frontend vẽ chart sớm.

**P2 — Nutrition lõi:**

- migration `7_foods, 8_meal_logs, 9_water_logs, 10_daily_targets`.
- `features/nutrition` chia sub-package `food, meal, target`.
- Seed ~50 món Việt phổ biến. Summary API.

**P3 — Ghép mục tiêu + Telegram + polish:**

- Recalc target khi profile đổi, cho phép override tay.
- Telegram: `/link` có sẵn, thêm `/can <kg>`, `/an <món> <lượng>`, `/homnay`.
- Index `(user_id, measured_at)`, `(user_id, log_date)`, unique `(user_id, date)` cho targets.

## 5. Out-of-scope V1

- Lịch tập / bài tập chi tiết, tích hợp đồng hồ/scale.
- Barcode, AI chụp ảnh món, micronutrient đầy đủ kiểu Cronometer.
- Social / coach / share thực đơn.

> Đề xuất bắt đầu từ **P0+P1** trước: chỉ cần profile + cân là đã có BMI/TDEE/trend để test luồng tập luyện, sau đó mới đổ dinh dưỡng vào.
