package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func inventoryBinding(provider, source string) (string, error) {
	switch provider {
	case "feishu":
		d, err := collector.FeishuTargetDigest(os.Getenv("SCARLET_FEISHU_DOC_TOKEN"), os.Getenv("SCARLET_FEISHU_MEMBER_OPEN_ID"))
		if err != nil {
			return "", err
		}
		source = d
	case "cmdb":
		key, err := collector.CatalogReferenceKey(os.Getenv("SCARLET_CATALOG_KEY_HEX"))
		if err != nil {
			return "", err
		}
		r, err := store.CMDBRegistration(source, key)
		if err != nil {
			return "", errors.New("CMDB 来源代号无效")
		}
		source = r.Source
	}
	return store.InventoryBindingDigest(provider, source), nil
}

func (c deliveryClient) preflight(ctx context.Context, binding string) error {
	body, _ := json.Marshal(map[string]string{"bindingDigest": binding})
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/preflight", bytes.NewReader(body))
	if err != nil {
		return errors.New("采集授权请求无效")
	}
	r.Header.Set("Authorization", "Bearer "+c.token)
	r.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(r)
	if err != nil {
		return errors.New("无法核对平台授权，本轮未读取来源")
	}
	defer resp.Body.Close()
	if d := agentpoll.RetryAfter(resp); d > 0 {
		return agentpoll.WaitError{Err: errors.New("平台繁忙，本轮未读取来源"), After: d}
	}
	if resp.StatusCode == http.StatusNoContent && len(resp.Header.Values("X-Scarlet-Inventory")) == 1 && resp.Header.Get("X-Scarlet-Inventory") == "authorized-v1" {
		return nil
	}
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		return &deliveryRejected{resp.StatusCode}
	}
	return errors.New("未能确认授权，请核对平台版本及状态，本轮未读取来源")
}

func collectAuthorized(ctx context.Context, provider, binding string, collect collectSource, delivery deliveryClient) error {
	if err := delivery.preflight(ctx, binding); err != nil {
		return err
	}
	return collectAndDeliver(ctx, provider, collect, delivery)
}
