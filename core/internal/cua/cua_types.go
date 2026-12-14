package cua

/* ScreenRect 是整屏截图的屏幕几何（虚拟屏幕原点与尺寸，物理像素）。 */
type ScreenRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

/* Element 是 UIA 树里的一个可见元素，坐标已换算为窗口截图坐标。 */
type Element struct {
	Role      string `json:"role"`
	Name      string `json:"name"`
	AID       string `json:"aid,omitempty"`
	X         int    `json:"x"`
	Y         int    `json:"y"`
	W         int    `json:"w"`
	H         int    `json:"h"`
	Enabled   bool   `json:"enabled"`
	Focusable bool   `json:"focusable,omitempty"`
	Offscreen bool   `json:"offscreen,omitempty"`
}

/* Center 返回元素中心点（窗口截图坐标）。 */
func (e Element) Center() (int, int) {
	return e.X + e.W/2, e.Y + e.H/2
}

/* Change 是两张画面的像素差异结果。 */
type Change struct {
	SameSize      bool    `json:"sameSize"` // 尺寸不同视为整体变化
	ChangedPixels int     `json:"changedPixels"`
	TotalPixels   int     `json:"totalPixels"`
	Ratio         float64 `json:"ratio"` // 变化像素占比（百分比 0-100）
	X             int     `json:"x"`
	Y             int     `json:"y"`
	W             int     `json:"w"`
	H             int     `json:"h"`
}

/* Changed 判断画面是否有实质变化（尺寸不同或变化像素 > 0）。 */
func (c Change) Changed() bool { return !c.SameSize || c.ChangedPixels > 0 }

/* HitInfo 是坐标命中测试结果（动作回执用）。 */
type HitInfo struct {
	TopApp     string `json:"topApp"`
	TopTitle   string `json:"topTitle"`
	TopClass   string `json:"topClass"`
	ChildClass string `json:"childClass,omitempty"`
	SameWindow bool   `json:"sameWindow"`
}

/* OCRWord 是一个识别词及其包围盒（截图像素坐标）。 */
type OCRWord struct {
	T string `json:"t"`
	X int    `json:"x"`
	Y int    `json:"y"`
	W int    `json:"w"`
	H int    `json:"h"`
}

/* OCRLine 是一行识别结果。 */
type OCRLine struct {
	Text  string    `json:"text"`
	Words []OCRWord `json:"words"`
}

/* OCRResult 是一次 OCR 的全部输出。 */
type OCRResult struct {
	Lang   string    `json:"lang"`
	Scaled int       `json:"scaled,omitempty"` // 识别前放大倍数（>1 时坐标已除回原图）
	Lines  []OCRLine `json:"lines"`
	Error  string    `json:"error,omitempty"`
}
