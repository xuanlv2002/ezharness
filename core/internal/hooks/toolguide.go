/*
Guide 是「工具怎么用」的通用载体：一个工具一段 guide，由引擎在组装期追加
到 system 尾部。

分层契约（三者各管一件事，不许互相复述）：

  - 工具描述（tools/*.go 的 Description）：工具**是什么**——动作清单、参数
    含义、返回结构。即接口定义，随代码走。
  - Guide（各工具的 XxxGuide()，经本类型挂到组装期）：**什么时候用、怎么选、
    坑在哪**。同样是那个工具自己的事，写在同一文件里。
  - <action>（systemprompt.go）：agent 自身的**行为逻辑**——怎么接任务、
    怎么做决定、交付与重试。不写具体工具的机制。

为什么分成三处：混在一起必然漂移——工具改了参数，描述与 action 两处都得改，
漏一处就是过期指引。分开后，「工具是什么」只有描述，「何时用它」只有它自己
的 guide，「怎么做事」只有 action，各自改各自的文件。

本文件只提供装配载体，**不承载任何具体工具的场景文本**——那些文本住在
tools 包里对应工具的文件里（如 tools.TermGuide）。
*/
package hooks

/* Guide 是一段静态 system 附录（GuideHook 实现）。 */
type Guide struct {
	name string
	text string
}

/* NewGuide name 用于调试与错误归因（不展示给模型）。 */
func NewGuide(name, text string) *Guide { return &Guide{name: name, text: text} }

func (g *Guide) Name() string { return g.name }

func (g *Guide) Guide() string { return g.text }

/* FuncGuide 是每轮现算的 guide：清单/状态随轮更新，不随 system base 冻结。 */
type FuncGuide struct {
	name string
	fn   func() string
}

/* NewFuncGuide fn 每轮组装期求值（读实时状态，空串则不输出）。 */
func NewFuncGuide(name string, fn func() string) *FuncGuide { return &FuncGuide{name: name, fn: fn} }

func (g *FuncGuide) Name() string { return g.name }

func (g *FuncGuide) Guide() string { return g.fn() }
