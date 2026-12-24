package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
)

func TestHidePublicUpstreamTaskFields(t *testing.T) {
	item := &dto.TaskDto{
		ChannelId: 21,
		Properties: model.Properties{
			OriginModelName:   "sd_2.0_special",
			UpstreamModelName: "sd_2.0_special",
		},
		Data: []byte(`{"data":{"cost":1.27,"status":"succeeded","model":"sd_2.0_special"}}`),
	}
	HidePublicUpstreamTaskFields(item)
	if item.ChannelId != 0 {
		t.Fatalf("channel id = %d", item.ChannelId)
	}
	props, ok := item.Properties.(model.Properties)
	if !ok {
		t.Fatalf("properties type %T", item.Properties)
	}
	if props.UpstreamModelName != "" {
		t.Fatalf("upstream model = %q", props.UpstreamModelName)
	}
	if props.OriginModelName != "sd_2.0_special" {
		t.Fatalf("origin model = %q", props.OriginModelName)
	}
	var root map[string]any
	if err := common.Unmarshal(item.Data, &root); err != nil {
		t.Fatal(err)
	}
	data, _ := root["data"].(map[string]any)
	if _, exists := data["cost"]; exists {
		t.Fatalf("cost still present: %v", data)
	}
	if data["status"] != "succeeded" {
		t.Fatalf("status = %v", data["status"])
	}
}
