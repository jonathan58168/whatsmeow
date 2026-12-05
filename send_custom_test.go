package whatsmeow

import (
	"testing"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func TestPixCardUsesIsolatedPaymentBusinessNode(t *testing.T) {
	message := &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{
			NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{
				Buttons: []*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{{Name: proto.String("payment_info")}},
			},
		},
	}}
	for _, msg := range []*waE2E.Message{message, {ViewOnceMessage: &waE2E.FutureProofMessage{Message: message}}} {
		content := (&Client{}).getMessageContent(waBinary.Node{Tag: "enc"}, msg, waBinary.Attrs{}, false, nodeExtraParams{})
		count := 0
		for _, node := range content {
			if node.Tag == "biz" {
				count++
				if node.Attrs["native_flow_name"] != "payment_info" || len(node.GetChildren()) != 0 {
					t.Fatal("Pix must use its own payment business metadata")
				}
			}
			if node.Tag == "bot" {
				t.Fatal("Pix must not inject a bot marker")
			}
		}
		if count != 1 {
			t.Fatalf("expected exactly one Pix business node, got %d", count)
		}
	}
}

func TestCustomButtonsAndListsKeepBusinessAttributes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		message *waE2E.Message
		kind    string
	}{
		{"buttons", &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{}}, "buttons"},
		{"list", &waE2E.Message{ListMessage: &waE2E.ListMessage{}}, "product_list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := &waE2E.Message{ViewOnceMessage: &waE2E.FutureProofMessage{Message: tc.message}}
			for _, message := range []*waE2E.Message{tc.message, wrapped} {
				attrs := getButtonAttributes(message)
				if attrs["type"] != tc.kind || attrs["v"] != "2" || !needsBizNode(message) {
					t.Fatalf("custom business attributes lost: %v", attrs)
				}
				content := (&Client{}).getMessageContent(waBinary.Node{Tag: "enc"}, message, waBinary.Attrs{}, false, nodeExtraParams{})
				if len(content) != 2 || content[1].Tag != "biz" {
					t.Fatal("button/list business node missing")
				}
				children := content[1].GetChildren()
				if len(children) != 1 || children[0].Tag != tc.name || children[0].Attrs["type"] != tc.kind {
					t.Fatal("button/list business node changed")
				}
			}
		})
	}
}

func TestCopyButtonDoesNotInjectUnverifiedBotMarker(t *testing.T) {
	copyMessage := &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{Buttons: []*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{
		{Name: proto.String("cta_copy"), ButtonParamsJSON: proto.String(`{"display_text":"Copy","copy_code":"123456"}`)},
	}}}}}
	for _, tc := range []struct {
		name    string
		server  string
		message *waE2E.Message
		extra   *waBinary.Node
		want    int
	}{
		{"phone", types.DefaultUserServer, copyMessage, nil, 0},
		{"lid", types.HiddenUserServer, copyMessage, nil, 0},
		{"wrapped", types.HiddenUserServer, &waE2E.Message{ViewOnceMessage: &waE2E.FutureProofMessage{Message: copyMessage}}, nil, 0},
		{"group", types.GroupServer, copyMessage, nil, 0},
		{"newsletter", types.NewsletterServer, copyMessage, nil, 0},
		{"text", types.DefaultUserServer, &waE2E.Message{Conversation: proto.String("text")}, nil, 0},
		{"reply", types.DefaultUserServer, &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{Buttons: []*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{{Name: proto.String("quick_reply")}}}}}}, nil, 0},
		{"existing", types.DefaultUserServer, copyMessage, &waBinary.Node{Tag: "bot", Attrs: waBinary.Attrs{"biz_bot": "1"}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := proto.Clone(tc.message)
			content := (&Client{}).getMessageContent(waBinary.Node{Tag: "enc"}, tc.message, waBinary.Attrs{"to": types.NewJID("123", tc.server)}, false, nodeExtraParams{botNode: tc.extra})
			bots, biz := 0, 0
			for _, node := range content {
				if node.Tag == "bot" {
					bots++
					if node.Attrs["biz_bot"] != "1" {
						t.Fatal("invalid marker")
					}
				}
				if node.Tag == "biz" {
					biz++
				}
			}
			if bots != tc.want {
				t.Fatalf("got %d bot nodes, want %d", bots, tc.want)
			}
			if needsBizNode(tc.message) && biz != 1 {
				t.Fatalf("expected one business node, got %d", biz)
			}
			if !proto.Equal(before, tc.message) {
				t.Fatal("source message modified")
			}
		})
	}
}

func TestCustomNativeFlowAndCarouselSurviveProtocolUpdate(t *testing.T) {
	native := &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{}}}}
	for _, message := range []*waE2E.Message{
		native,
		{ViewOnceMessage: &waE2E.FutureProofMessage{Message: native}},
		{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: native}},
		{ViewOnceMessageV2Extension: &waE2E.FutureProofMessage{Message: native}},
		{EphemeralMessage: &waE2E.FutureProofMessage{Message: native}},
	} {
		node, ok := getNativeFlowBizNode(message)
		if !ok || node.Tag != "biz" || !needsBizNode(message) {
			t.Fatal("native flow wrapper lost")
		}
		interactive := node.GetChildren()
		if len(interactive) != 1 || interactive[0].Attrs["type"] != "native_flow" {
			t.Fatal("native flow business type changed")
		}
		flow := interactive[0].GetChildren()
		if len(flow) != 1 || flow[0].Attrs["name"] != "mixed" || flow[0].Attrs["v"] != "9" {
			t.Fatal("custom native flow attributes changed")
		}
	}
	carousel := &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{InteractiveMessage: &waE2E.InteractiveMessage_CarouselMessage_{CarouselMessage: &waE2E.InteractiveMessage_CarouselMessage{Cards: []*waE2E.InteractiveMessage{native.InteractiveMessage}}}}}
	data, err := proto.Marshal(carousel)
	if err != nil {
		t.Fatal(err)
	}
	var decoded waE2E.Message
	if err = proto.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !needsBizNode(&decoded) || len(decoded.GetInteractiveMessage().GetCarouselMessage().GetCards()) != 1 || !proto.Equal(carousel, &decoded) {
		t.Fatal("carousel protocol changed")
	}
}

func TestCopyMessagesKeepAcceptedMixedFlowWithoutBot(t *testing.T) {
	for _, tc := range []struct {
		name    string
		server  string
		buttons []string
		want    string
	}{
		{"copy_phone", types.DefaultUserServer, []string{"cta_copy"}, "mixed"},
		{"copy_lid", types.HiddenUserServer, []string{"cta_copy"}, "mixed"},
		{"two_copy", types.DefaultUserServer, []string{"cta_copy", "cta_copy"}, "mixed"},
		{"reply", types.DefaultUserServer, []string{"quick_reply"}, "mixed"},
		{"url", types.DefaultUserServer, []string{"cta_url"}, "mixed"},
		{"mixed", types.DefaultUserServer, []string{"cta_copy", "quick_reply"}, "mixed"},
		{"url_copy", types.DefaultUserServer, []string{"cta_url", "cta_copy"}, "mixed"},
		{"group", types.GroupServer, []string{"cta_copy"}, "mixed"},
		{"newsletter", types.NewsletterServer, []string{"cta_copy"}, "mixed"},
		{"empty", types.DefaultUserServer, nil, "mixed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flow := &waE2E.InteractiveMessage_NativeFlowMessage{}
			for _, name := range tc.buttons {
				flow.Buttons = append(flow.Buttons, &waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{Name: proto.String(name)})
			}
			message := &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: flow}}}
			for _, wrapped := range []*waE2E.Message{message, {ViewOnceMessage: &waE2E.FutureProofMessage{Message: message}}, {EphemeralMessage: &waE2E.FutureProofMessage{Message: message}}} {
				before := proto.Clone(wrapped)
				content := (&Client{}).getMessageContent(waBinary.Node{Tag: "enc"}, wrapped, waBinary.Attrs{"to": types.NewJID("123", tc.server)}, false, nodeExtraParams{})
				if len(content) != 2 || content[1].Tag != "biz" {
					t.Fatal("unexpected extra nodes")
				}
				interactive := content[1].GetChildren()
				native := interactive[0].GetChildren()
				if native[0].Attrs["name"] != tc.want || native[0].Attrs["v"] != "9" {
					t.Fatalf("unexpected native flow: %v", native[0].Attrs)
				}
				if !proto.Equal(before, wrapped) {
					t.Fatal("message contents were changed")
				}
			}
		})
	}
}
