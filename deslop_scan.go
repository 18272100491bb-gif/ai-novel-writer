package main

import (
	"fmt"
	"strings"
)

type deslopRule struct {
	label     string
	terms     []string
	maxPer1k  float64
	minCount  int
	fixAdvice string
}

var deslopRulesZH = []deslopRule{
	{
		label:     "比喻高频词",
		terms:     []string{"宛如", "犹如", "仿佛"},
		maxPer1k:  2.0,
		minCount:  2,
		fixAdvice: "删减或换成更贴合当下场景的具体比喻",
	},
	{
		label:     "被动情绪副词",
		terms:     []string{"不禁", "不由自主"},
		maxPer1k:  1.0,
		minCount:  2,
		fixAdvice: "直接写动作或改为“下意识/忍不住”（低频使用）",
	},
	{
		label:     "模板化节奏副词",
		terms:     []string{"微微", "缓缓", "徐徐", "悄然"},
		maxPer1k:  3.0,
		minCount:  3,
		fixAdvice: "删去修饰或改成具体的动作速度/方式",
	},
	{
		label:     "高频转折词",
		terms:     []string{"竟然", "居然"},
		maxPer1k:  2.0,
		minCount:  2,
		fixAdvice: "改写句式，用事实反差制造意外感",
	},
	{
		label:     "模糊神态词",
		terms:     []string{"意味深长", "若有所思", "目光深邃"},
		maxPer1k:  1.0,
		minCount:  2,
		fixAdvice: "换成具体的眼神、停顿或小动作",
	},
	{
		label:     "AI高频套语",
		terms:     []string{"眼中闪过一丝", "瞳孔微缩", "嘴角微微上扬", "嘴角勾起一抹", "心中暗道", "淡淡地说道", "缓缓说道", "在这一刻", "不得不说"},
		maxPer1k:  1.5,
		minCount:  2,
		fixAdvice: "直接写动作/心理本身，删掉标签化过渡",
	},
	{
		label:     "生硬过渡连接词",
		terms:     []string{"与此同时", "正因如此", "总而言之", "毫无疑问", "值得一提的是"},
		maxPer1k:  1.0,
		minCount:  2,
		fixAdvice: "直接切场景或用具体时间/动作衔接",
	},
}

var deslopRulesEN = []deslopRule{
	{
		label:     "overused framing phrases",
		terms:     []string{"in that moment", "couldn't help but", "a wave of", "a flicker of", "a hint of", "let out a breath he didn't know he was holding"},
		maxPer1k:  1.5,
		minCount:  2,
		fixAdvice: "replace with concrete action or sensory detail",
	},
	{
		label:     "transition fillers",
		terms:     []string{"meanwhile", "furthermore", "moreover", "needless to say", "all in all"},
		maxPer1k:  1.5,
		minCount:  2,
		fixAdvice: "cut filler transitions and move directly into the next beat",
	},
}

// scanDeslopIssues runs a 0-token deterministic scan for high-frequency AI clichés
// and repetitive paragraph patterns. Returns a GateReport ("deslop_scan").
func scanDeslopIssues(content, lang string) GateReport {
	report := GateReport{Gate: "deslop_scan", Passed: true}
	content = strings.TrimSpace(content)
	if content == "" {
		return report
	}

	units := countProseUnits(content)
	if units <= 0 {
		return report
	}
	scale := float64(units) / 1000.0
	if scale < 1.0 {
		scale = 1.0
	}

	isEN := NormalizeLanguage(lang) == LangEN
	rules := deslopRulesZH
	searchText := content
	if isEN {
		rules = deslopRulesEN
		searchText = strings.ToLower(content)
	}

	for _, rule := range rules {
		total := 0
		var hits []string
		for _, term := range rule.terms {
			c := strings.Count(searchText, term)
			if c > 0 {
				total += c
				hits = append(hits, fmt.Sprintf("「%s」×%d", term, c))
			}
		}
		if total >= rule.minCount && float64(total)/scale > rule.maxPer1k {
			if isEN {
				report.Issues = append(report.Issues, fmt.Sprintf(
					"[deslop] %s (%d hits, %.1f/1k words): %s — %s",
					rule.label, total, float64(total)/scale, strings.Join(hits, ", "), rule.fixAdvice,
				))
			} else {
				report.Issues = append(report.Issues, fmt.Sprintf(
					"[词频预筛] %s共 %d 次（%.1f 次/千字）：%s。建议：%s",
					rule.label, total, float64(total)/scale, strings.Join(hits, "、"), rule.fixAdvice,
				))
			}
		}
	}

	if !isEN {
		if run := longestSameStartRunZH(content); run >= 3 {
			report.Issues = append(report.Issues, fmt.Sprintf(
				"[句式预筛] 存在连续 %d 段以相同起首词开头，建议变换段落开头方式（动作/环境/对话交替）",
				run,
			))
		}
	}

	report.Passed = len(report.Issues) == 0
	return report
}

// longestSameStartRunZH detects consecutive non-empty narrative paragraphs starting
// with the same 2 runes (ignoring leading dialogue quotes/spaces).
func longestSameStartRunZH(content string) int {
	lines := strings.Split(content, "\n")
	maxRun := 0
	curRun := 0
	prevPrefix := ""

	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "“") || strings.HasPrefix(line, "\"") || strings.HasPrefix(line, "「") {
			curRun = 0
			prevPrefix = ""
			continue
		}
		rs := []rune(line)
		if len(rs) < 2 {
			curRun = 0
			prevPrefix = ""
			continue
		}
		prefix := string(rs[:2])
		if prefix == prevPrefix {
			curRun++
		} else {
			prevPrefix = prefix
			curRun = 1
		}
		if curRun > maxRun {
			maxRun = curRun
		}
	}
	return maxRun
}
