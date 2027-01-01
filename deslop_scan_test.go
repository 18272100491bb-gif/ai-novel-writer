package main

import (
	"strings"
	"testing"
)

func TestScanDeslopIssuesZH(t *testing.T) {
	t.Run("clean_prose_passes", func(t *testing.T) {
		prose := "雨点砸在铁皮檐上，啪嗒响个不停。林风把钥匙塞回裤袋，转身推开了巷口那扇掉漆的木门。店里亮着一盏黄灯泡，老板正低头剥橘子，连眼皮都没抬一下。\n\n“还有面吗？”\n\n“锅里最后一把。”"
		r := scanDeslopIssues(prose, LangZH)
		if !r.Passed || len(r.Issues) != 0 {
			t.Fatalf("expected clean prose to pass, got passed=%v issues=%v", r.Passed, r.Issues)
		}
	})

	t.Run("cliche_overload_fails", func(t *testing.T) {
		prose := "他眼中闪过一丝寒光，瞳孔微缩，嘴角微微上扬。他不禁后退半步，不由自主握紧拳头，眼中闪过一丝杀意。"
		r := scanDeslopIssues(prose, LangZH)
		if r.Passed || len(r.Issues) < 2 {
			t.Fatalf("expected cliche prose to fail with >=2 issues, got passed=%v issues=%v", r.Passed, r.Issues)
		}
	})

	t.Run("same_start_run_detected", func(t *testing.T) {
		prose := "林风推开门。\n\n林风看了一眼桌上。\n\n林风坐了下来。"
		r := scanDeslopIssues(prose, LangZH)
		if r.Passed {
			t.Fatalf("expected consecutive same-start paragraphs to fail")
		}
		found := false
		for _, issue := range r.Issues {
			if strings.Contains(issue, "连续 3 段") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected same-start issue, got %v", r.Issues)
		}
	})
}

func TestScanDeslopIssuesEN(t *testing.T) {
	prose := "In that moment he felt a wave of dread. In that moment he saw a flicker of fear. Meanwhile the clock ticked. Meanwhile the door creaked."
	r := scanDeslopIssues(prose, LangEN)
	if r.Passed || len(r.Issues) == 0 {
		t.Fatalf("expected EN cliche prose to fail, got passed=%v issues=%v", r.Passed, r.Issues)
	}
}
