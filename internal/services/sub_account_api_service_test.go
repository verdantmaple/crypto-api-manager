package services

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crypto-manager/internal/crypto"
	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/models"
)

const (
	testFullKey  = "AbCdEf0123456789AbCdEf0123456789AbCdEf0123456789AbCdEf0123456789"
	testOtherKey = "ZzYyXx9876543210ZzYyXx9876543210ZzYyXx9876543210ZzYyXx9876543210"
)

type fakeSubAPIClient struct {
	exchanges.ExchangeClient
	exchanges.SubAccountAPIClient
	mu        sync.Mutex
	keys      []models.RemoteSubAccountKey
	err       error
	ipCalls   []string
	listCalls int
}

func (f *fakeSubAPIClient) GetAPIRestrictions(context.Context) (*models.RemoteAPIRestrictions, error) {
	return &models.RemoteAPIRestrictions{IPRestrict: true, EnableSpotAndMargin: true}, f.err
}
func (f *fakeSubAPIClient) ListSubAccounts(context.Context) ([]models.RemoteSubAccount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listCalls++
	if f.err != nil {
		return nil, f.err
	}
	return []models.RemoteSubAccount{{Email: "Sub1@example.com", Remark: "子账户1"}, {Email: "sub2@example.com", IsFrozen: true}}, nil
}
func (f *fakeSubAPIClient) ListSubAccountKeys(context.Context, string) ([]models.RemoteSubAccountKey, error) {
	return f.keys, f.err
}
func (f *fakeSubAPIClient) GetSubAccountKeyIP(_ context.Context, _ string, apiKey string) (*models.RemoteKeyIP, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ipCalls = append(f.ipCalls, apiKey)
	if f.err != nil {
		return nil, f.err
	}
	return &models.RemoteKeyIP{Restrict: true, IPList: []string{"203.0.113.10"}}, nil
}

type subAPIEnv struct {
	svc    *SubAccountAPIService
	client *fakeSubAPIClient
	ids    map[string]uint
}

func newSubAPIEnv(t *testing.T) *subAPIEnv {
	t.Helper()
	if err := database.Initialize(filepath.Join(t.TempDir(), "t.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	aes, err := crypto.NewAESCrypto(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	enc := func(v string) string {
		out, err := aes.Encrypt(v)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ids := make(map[string]uint)
	add := func(name string, rec models.APIKey) uint {
		rec.APIKey = enc(rec.APIKey)
		rec.SecretKey = enc("secret")
		if rec.WSKey != "" {
			rec.WSKey = enc(rec.WSKey)
		}
		rec.IsActive = true
		if err := database.GetDB().Create(&rec).Error; err != nil {
			t.Fatal(err)
		}
		ids[name] = rec.ID
		return rec.ID
	}
	bn := models.ExchangeBinance
	m2 := add("m2", models.APIKey{UserID: 1, Exchange: bn, APIMode: models.APIModeWebSocket, AccountName: "主账户", Label: "主", APIKey: "mw"})
	add("m1", models.APIKey{UserID: 1, Exchange: bn, APIMode: models.APIModeREST, AccountName: "主账户", Label: "主", APIKey: "mr"})
	add("s1", models.APIKey{UserID: 1, Exchange: bn, APIMode: models.APIModeREST, AccountName: "子1", Label: "子", APIKey: "x", SubAccountEmail: " sub1@EXAMPLE.com", ParentKeyID: &m2})
	add("s2", models.APIKey{UserID: 1, Exchange: bn, APIMode: models.APIModeWebSocket, AccountName: "子1", Label: "子", APIKey: testFullKey, WSKey: testFullKey, ParentKeyID: &m2})
	add("solo", models.APIKey{UserID: 1, Exchange: bn, APIMode: models.APIModeREST, AccountName: "独立", Label: "独", APIKey: "y"})
	add("okx", models.APIKey{UserID: 1, Exchange: models.ExchangeOKX, APIMode: models.APIModeREST, AccountName: "okx", Label: "o", APIKey: "z"})
	add("other", models.APIKey{UserID: 2, Exchange: bn, APIMode: models.APIModeREST, AccountName: "别人", Label: "b", APIKey: testOtherKey})

	client := &fakeSubAPIClient{keys: []models.RemoteSubAccountKey{
		{Name: "ws", APIKey: testFullKey, Permissions: []string{models.SubKeyPermFutures}},
		{Name: "unknown", APIKey: testOtherKey, Permissions: []string{}},
		{Name: "masked", APIKey: "AbCd****6789", Permissions: []string{}},
	}}
	vault := NewVaultService(aes, "")
	vault.rememberPassword("pw")
	svc := NewSubAccountAPIService(&ExchangeService{clients: make(map[uint]exchanges.ExchangeClient)}, NewAPIKeyService(aes), vault, NewOperationLogService())
	svc.settleWait = 0
	svc.getClient = func(id uint) (exchanges.ExchangeClient, error) {
		if id != ids["m1"] && id != ids["solo"] {
			t.Errorf("应使用主账户的 REST 记录,实际用了 %d", id)
		}
		return client, nil
	}
	return &subAPIEnv{svc: svc, client: client, ids: ids}
}

func TestSubAPIListMasters(t *testing.T) {
	env := newSubAPIEnv(t)
	got, err := env.svc.ListMasters(1)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if got[0].Name != "主账户" || got[0].KeyID != env.ids["m1"] || got[0].LocalSubCount != 1 || len(got[0].KeyIDs) != 2 {
		t.Fatalf("主账户不对: %+v", got[0])
	}
	if got[1].Name != "独立" || got[1].LocalSubCount != 0 {
		t.Fatalf("独立账户不对: %+v", got[1])
	}
}

func TestSubAPIRejectsNonMaster(t *testing.T) {
	env := newSubAPIEnv(t)
	for _, id := range []uint{env.ids["s1"], env.ids["s2"], env.ids["okx"], 9999} {
		if _, err := env.svc.ListSubAccounts(id); err == nil {
			t.Fatalf("记录 %d 应被拒绝", id)
		}
	}
	if env.client.listCalls != 0 {
		t.Fatal("被拒绝的不应发请求")
	}
}

func TestSubAPIListSubAccounts(t *testing.T) {
	env := newSubAPIEnv(t)
	got, err := env.svc.ListSubAccounts(env.ids["m2"])
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if got[0].LocalName != "子1" || len(got[0].LocalKeyIDs) != 2 || got[1].LocalName != "" || !got[1].IsFrozen {
		t.Fatalf("匹配不对: %+v", got)
	}
}

func TestSubAPIKeysNeverExposeFullKey(t *testing.T) {
	env := newSubAPIEnv(t)
	got, err := env.svc.ListSubAccountKeys(env.ids["m1"], "sub1@example.com")
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), testFullKey) || strings.Contains(string(raw), testOtherKey) {
		t.Fatal("返回内容含完整 Key")
	}
	if len(got[0].LocalKeys) != 1 || got[0].LocalKeys[0].KeyID != env.ids["s2"] || !got[0].Complete {
		t.Fatalf("本地匹配不对: %+v", got[0])
	}
	if len(got[1].LocalKeys) != 0 {
		t.Fatal("别的用户的记录不应匹配")
	}
	if got[2].Complete || got[2].Masked != "AbCd****6789" {
		t.Fatalf("打码 Key 处理不对: %+v", got[2])
	}

	ip, err := env.svc.GetSubAccountKeyIP(env.ids["m1"], "SUB1@example.com", got[0].Ref)
	if err != nil || !ip.Restrict || len(env.client.ipCalls) != 1 || env.client.ipCalls[0] != testFullKey {
		t.Fatalf("%+v %v %v", ip, err, env.client.ipCalls)
	}

	for _, c := range [][2]string{{"sub1@example.com", got[2].Ref}, {"sub1@example.com", "nope"}, {"sub2@example.com", got[0].Ref}} {
		if _, err := env.svc.GetSubAccountKeyIP(env.ids["m1"], c[0], c[1]); err == nil {
			t.Fatalf("应拒绝 %v", c)
		}
	}
	if len(env.client.ipCalls) != 1 {
		t.Fatal("被拒绝的不应发请求")
	}
}

func TestSubAPIRejectsForeignEmail(t *testing.T) {
	env := newSubAPIEnv(t)
	if _, err := env.svc.ListSubAccountKeys(env.ids["m1"], "evil@example.com"); err == nil {
		t.Fatal("应拒绝")
	}
	if env.client.listCalls != 1 {
		t.Fatalf("listCalls=%d", env.client.listCalls)
	}
}

func TestSubAPIErrorRedacted(t *testing.T) {
	env := newSubAPIEnv(t)
	if _, err := env.svc.ListSubAccountKeys(env.ids["m1"], "sub1@example.com"); err != nil {
		t.Fatal(err)
	}
	ref := subKeyRef(testFullKey)
	env.client.err = errors.New(`请求失败: Get "https://api.binance.com/sapi/v1/x?subAccountApiKey=` + testFullKey + `&signature=deadbeef": timeout`)
	_, err := env.svc.GetSubAccountKeyIP(env.ids["m1"], "sub1@example.com", ref)
	if err == nil || strings.Contains(err.Error(), testFullKey) || strings.Contains(err.Error(), "deadbeef") {
		t.Fatalf("错误未脱敏: %v", err)
	}
	env.client.err = errors.New("Binance API 错误 [-2015]: Invalid API-key, IP, or permissions for action.")
	if _, err = env.svc.ListSubAccounts(env.ids["m1"]); err == nil || !strings.Contains(err.Error(), "出口 IP") {
		t.Fatalf("缺少处理说明: %v", err)
	}
}

func TestSubAPIWaitTurnDisabledByDefault(t *testing.T) {
	svc := NewSubAccountAPIService(&ExchangeService{}, nil, nil, nil)
	svc.window = 300 * time.Millisecond
	start := time.Now()
	for i := 0; i < subAPIMaxPerWindow*3; i++ {
		svc.waitTurn(1, subAPIEndpointIP)
	}
	if used := time.Since(start); used > 100*time.Millisecond {
		t.Fatalf("默认不应限速等待: %v", used)
	}
	if r := svc.checkIPWriteBudget(1); r != nil {
		t.Fatalf("默认不应检查余量: %+v", r)
	}
}

func TestSubAPIWaitTurn(t *testing.T) {
	svc := NewSubAccountAPIService(&ExchangeService{}, nil, nil, nil)
	svc.window = 300 * time.Millisecond
	svc.localLimit = true
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < subAPIMaxPerWindow; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); svc.waitTurn(1, subAPIEndpointIP) }()
	}
	wg.Wait()
	svc.waitTurn(1, subAPIEndpointKeys)
	svc.waitTurn(2, subAPIEndpointIP)
	if used := time.Since(start); used > 200*time.Millisecond {
		t.Fatalf("前 50 次和其它接口不应等待: %v", used)
	}
	svc.waitTurn(1, subAPIEndpointIP)
	if used := time.Since(start); used < 290*time.Millisecond {
		t.Fatalf("第 51 次没有等待: %v", used)
	}
}

func TestIPLabelCRUD(t *testing.T) {
	env := newSubAPIEnv(t)
	a, err := env.svc.SaveIPLabel(1, 0, " 203.0.113.10 ", " 家里 ")
	if err != nil || a.IP != "203.0.113.10" || a.Label != "家里" {
		t.Fatalf("%+v %v", a, err)
	}

	for _, c := range [][2]string{{"203.0.113.10", "x"}, {"::ffff:203.0.113.10", "x"}, {"999.1.1.1", "x"}, {"203.0.113.0/24", "x"}, {"fe80::1%eth0", "x"}, {"203.0.113.11", " "}, {"203.0.113.11", strings.Repeat("长", 51)}} {
		if _, err := env.svc.SaveIPLabel(1, 0, c[0], c[1]); err == nil {
			t.Fatalf("应拒绝 %v", c)
		}
	}
	if _, err := env.svc.SaveIPLabel(1, a.ID, "203.0.113.10", "办公室"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.SaveIPLabel(2, a.ID, "203.0.113.10", "别人"); err == nil {
		t.Fatal("别的用户不能改")
	}
	if err := env.svc.DeleteIPLabel(2, a.ID); err == nil {
		t.Fatal("别的用户不能删")
	}
	list, _ := env.svc.ListIPLabels(1)
	if len(list) != 1 || list[0].Label != "办公室" {
		t.Fatalf("%+v", list)
	}
	if err := env.svc.DeleteIPLabel(1, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.SaveIPLabel(1, 0, "203.0.113.10", "再加"); err != nil {
		t.Fatalf("删除后应能重新添加: %v", err)
	}
}
