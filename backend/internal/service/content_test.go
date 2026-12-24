package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"yabox/internal/model"
)

func TestKnowledgeAndNoticeHTMLPreservationAndAccessRendering(t *testing.T) {
	c, db, _, _ := newTestEnv(t)
	ctx := context.Background()

	if err := c.Setting.SaveBatch(ctx, map[string]any{
		"app_name":      "NimbusNet",
		"subscribe_url": "https://sub.nimbus.example",
	}); err != nil {
		t.Fatalf("SaveBatch: %v", err)
	}

	plan := seedPlan(t, db, "Pro", 1, 100, map[string]int64{model.PeriodMonthly: 1000})
	activeUser := seedUser(t, db, "active@example.com", "pass12345")
	inactiveUser := seedUser(t, db, "inactive@example.com", "pass12345")

	exp := time.Now().Add(48 * time.Hour).Unix()
	activeUser.PlanID = &plan.ID
	activeUser.ExpiredAt = &exp
	if err := db.Save(activeUser).Error; err != nil {
		t.Fatalf("save active user: %v", err)
	}

	rawHTMLDoc := `<p><a href="https://dl.example.com/win.exe" target="_blank">国外下载 Windows 文件</a> <br/> 国内请使用下面的链接下载 <br/> <a href="https://cn.example.com/win.exe" target="_blank">国内下载 Windows 文件</a> 密码:ehnb</p>
<img src="https://cdn.example.com/guide.png" alt="guide" />
<table><thead><tr><th>站点</th><th>订阅</th></tr></thead><tbody><tr><td>{{site_name}}</td><td><a href="{{subscribe_url}}" target="_blank">一键订阅</a></td></tr></tbody></table>
<!--access start-->
<div class="sub-box"><a href="{{subscribe_url}}" target="_blank">VIP 专属订阅</a><br/>Token: {{subscribe_token}}</div>
<!--access end-->
<!-- ACCESS START -->
<p>Encoded: {{url_encode_subscribe_url}}</p>
<!-- ACCESS END -->`

	savedDoc, err := c.Content.SaveKnowledge(ctx, SaveKnowledgeInput{
		Language: "zh-CN",
		Category: "Windows",
		Title:    "Windows 使用教程",
		Body:     rawHTMLDoc,
		Show:     true,
	})
	if err != nil {
		t.Fatalf("SaveKnowledge: %v", err)
	}

	// Admin fetch preserves exact raw HTML & access markers without HTML escaping
	adminDoc, err := c.Content.GetKnowledgeByID(ctx, savedDoc.ID)
	if err != nil {
		t.Fatalf("GetKnowledgeByID: %v", err)
	}
	if adminDoc.Body != rawHTMLDoc {
		t.Fatalf("admin doc body was modified/escaped:\ngot:  %q\nwant: %q", adminDoc.Body, rawHTMLDoc)
	}

	// Active user gets raw HTML intact + access blocks revealed + variables substituted
	expectedSubURL := "https://sub.nimbus.example/feed/" + activeUser.Token
	activeDoc, err := c.Content.GetKnowledgeDetailForUser(ctx, savedDoc.ID, activeUser)
	if err != nil {
		t.Fatalf("GetKnowledgeDetailForUser(active): %v", err)
	}
	for _, want := range []string{
		`<a href="https://dl.example.com/win.exe" target="_blank">国外下载 Windows 文件</a>`,
		`<br/>`,
		`<img src="https://cdn.example.com/guide.png" alt="guide" />`,
		`<table><thead><tr><th>站点</th><th>订阅</th></tr></thead>`,
		`<td>NimbusNet</td>`,
		`<a href="` + expectedSubURL + `" target="_blank">一键订阅</a>`,
		`<div class="sub-box"><a href="` + expectedSubURL + `" target="_blank">VIP 专属订阅</a><br/>Token: ` + activeUser.Token + `</div>`,
		`<p>Encoded: https%3A%2F%2Fsub.nimbus.example%2Ffeed%2F` + activeUser.Token + `</p>`,
	} {
		if !strings.Contains(activeDoc.Body, want) {
			t.Errorf("active doc missing expected fragment %q\nbody: %s", want, activeDoc.Body)
		}
	}
	for _, unwanted := range []string{"&lt;a ", "&lt;br", "<!--access start-->", "<!-- ACCESS START -->"} {
		if strings.Contains(activeDoc.Body, unwanted) {
			t.Errorf("active doc contains unexpected escaped/marker fragment %q", unwanted)
		}
	}

	// Inactive user keeps public HTML intact while both access blocks are stripped
	inactiveDoc, err := c.Content.GetKnowledgeDetailForUser(ctx, savedDoc.ID, inactiveUser)
	if err != nil {
		t.Fatalf("GetKnowledgeDetailForUser(inactive): %v", err)
	}
	if !strings.Contains(inactiveDoc.Body, `<a href="https://dl.example.com/win.exe" target="_blank">国外下载 Windows 文件</a>`) {
		t.Errorf("inactive doc lost public HTML link: %s", inactiveDoc.Body)
	}
	if strings.Contains(inactiveDoc.Body, "VIP 专属订阅") || strings.Contains(inactiveDoc.Body, "Encoded:") {
		t.Errorf("inactive doc leaked access-protected HTML: %s", inactiveDoc.Body)
	}

	// Notice HTML preservation
	rawHTMLNotice := `<b>系统维护通知</b><br/><a href="https://status.example.com" target="_blank">查看状态页</a><table><tr><td>香港</td><td>正常</td></tr></table>`
	savedNotice, err := c.Content.SaveNotice(ctx, SaveNoticeInput{
		Title:   "维护公告",
		Content: rawHTMLNotice,
		Show:    true,
		Tags:    []string{"popup"},
	})
	if err != nil {
		t.Fatalf("SaveNotice: %v", err)
	}
	notices, total, err := c.Content.ListNotices(ctx, true, 1, 10)
	if err != nil || total != 1 || len(notices) != 1 {
		t.Fatalf("ListNotices failed: total=%d len=%d err=%v", total, len(notices), err)
	}
	if notices[0].ID != savedNotice.ID || notices[0].Content != rawHTMLNotice {
		t.Fatalf("notice HTML was modified:\ngot:  %q\nwant: %q", notices[0].Content, rawHTMLNotice)
	}
}
