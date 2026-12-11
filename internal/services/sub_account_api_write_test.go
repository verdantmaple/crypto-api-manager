package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/exchanges"
	"github.com/crypto-manager/internal/exchanges/binance"
	"github.com/crypto-manager/internal/models"
)

const testNewKey = "NewKey0123456789NewKey0123456789NewKey0123456789NewKey0123456789"

type fakeSubBinance struct {
	exchanges.ExchangeClient
	keys         []models.RemoteSubAccountKey
	restrict     map[string]bool
	ips          map[string][]string
	overwrite    bool
	rejectDup    bool
	setCalls     int
	setErrOnCall int
	log          []string

	setErr, delErr, permErr, createErr, dropErr, ipErr, listErr error
	applyDespiteErr                                             bool
	ignoreSet, ignoreDel                                        bool
	ipErrAfter                                                  int
	ipQueries                                                   int
	secret                                                      string
	secretForEd25519                                            bool
	lastCreate                                                  models.RemoteCreateKeyRequest
	createHook                                                  func()
}

func newFakeSubBinance() *fakeSubBinance {
	return &fakeSubBinance{
		keys: []models.RemoteSubAccountKey{
			{Name: "ws", APIKey: testFullKey, Permissions: []string{models.SubKeyPermFutures, models.SubKeyPermFIXReading}},
			{Name: "other", APIKey: testOtherKey, Permissions: []string{}},
		},
		restrict: map[string]bool{testFullKey: true},
		ips:      map[string][]string{testFullKey: {"192.0.2.1", "192.0.2.2"}},
		secret:   "HMACSECRETVALUE",
	}
}

func (f *fakeSubBinance) GetAPIRestrictions(context.Context) (*models.RemoteAPIRestrictions, error) {
	return &models.RemoteAPIRestrictions{}, nil
}
func (f *fakeSubBinance) ListSubAccounts(context.Context) ([]models.RemoteSubAccount, error) {
	return []models.RemoteSubAccount{{Email: "sub1@example.com"}, {Email: "sub2@example.com"}}, nil
}
func (f *fakeSubBinance) ListSubAccountKeys(context.Context, string) ([]models.RemoteSubAccountKey, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]models.RemoteSubAccountKey{}, f.keys...), nil
}
func (f *fakeSubBinance) GetSubAccountKeyIP(_ context.Context, _ string, k string) (*models.RemoteKeyIP, error) {
	f.ipQueries++
	if f.ipErr != nil && f.ipQueries > f.ipErrAfter {
		return nil, f.ipErr
	}
	return &models.RemoteKeyIP{Restrict: f.restrict[k], IPList: append([]string{}, f.ips[k]...)}, nil
}
func (f *fakeSubBinance) SetSubAccountKeyIP(_ context.Context, _ string, k string, restrict bool, ips []string) error {
	f.log = append(f.log, fmt.Sprintf("set %v %s", restrict, strings.Join(ips, ",")))
	f.setCalls++
	setErr := f.setErr
	if f.setErrOnCall > 0 && f.setCalls != f.setErrOnCall {
		setErr = nil
	}
	if setErr != nil && !f.applyDespiteErr {
		return setErr
	}
	if f.ignoreSet {
		return nil
	}

	if restrict && f.rejectDup && !f.overwrite && f.restrict[k] && len(intersect(ips, f.ips[k])) > 0 {
		return errors.New("Binance API 错误 [-9000]: Illegel IP address.")
	}
	f.restrict[k] = restrict
	if restrict {
		if f.overwrite {
			f.ips[k] = append([]string{}, ips...)
		} else {
			f.ips[k] = uniqueStrings(append(f.ips[k], ips...))
		}
	}
	return setErr
}
func (f *fakeSubBinance) DeleteSubAccountKeyIPs(_ context.Context, _ string, k string, ips []string) error {
	f.log = append(f.log, "del "+strings.Join(ips, ","))
	if f.delErr != nil {
		return f.delErr
	}
	if !f.ignoreDel {
		f.ips[k] = subtract(f.ips[k], ips)
	}
	return nil
}
func (f *fakeSubBinance) SetSubAccountKeyPermissions(_ context.Context, _ string, k string, perms []string) error {
	f.log = append(f.log, "perm "+strings.Join(perms, ","))
	if f.permErr != nil {
		return f.permErr
	}
	for i := range f.keys {
		if f.keys[i].APIKey == k {
			f.keys[i].Permissions = append(intersect(f.keys[i].Permissions, []string{models.SubKeyPermFIXReading}), perms...)
		}
	}
	return nil
}
func (f *fakeSubBinance) CreateSubAccountKey(_ context.Context, req models.RemoteCreateKeyRequest) (*models.RemoteCreatedKey, error) {
	f.log = append(f.log, "create "+req.Name)
	f.lastCreate = req
	if f.createHook != nil {
		f.createHook()
	}
	if f.createErr == nil || f.applyDespiteErr {
		f.keys = append(f.keys, models.RemoteSubAccountKey{Name: req.Name, APIKey: testNewKey, Permissions: req.Permissions})
		f.restrict[testNewKey] = true
		f.ips[testNewKey] = req.IPs
	}
	if f.createErr != nil {
		return nil, f.createErr
	}

	secret := f.secret
	if req.PublicKeyPEM != "" && !f.secretForEd25519 {
		secret = ""
	}
	return &models.RemoteCreatedKey{APIKey: testNewKey, SecretKey: secret, Status: "2", IPList: req.IPs}, nil
}
func (f *fakeSubBinance) DeleteSubAccountKey(_ context.Context, _ string, k string) error {
	f.log = append(f.log, "drop")
	if f.dropErr != nil {
		return f.dropErr
	}
	for i := range f.keys {
		if f.keys[i].APIKey == k {
			f.keys = append(f.keys[:i:i], f.keys[i+1:]...)
			break
		}
	}
	return nil
}

func newWriteEnv(t *testing.T) (*subAPIEnv, *fakeSubBinance) {
	t.Helper()
	env := newSubAPIEnv(t)
	fake := newFakeSubBinance()
	env.svc.getClient = func(uint) (exchanges.ExchangeClient, error) { return fake, nil }
	for _, email := range []string{"sub1@example.com", "sub2@example.com"} {
		if _, err := env.svc.ListSubAccountKeys(env.ids["m1"], email); err != nil {
			t.Fatal(err)
		}
	}
	return env, fake
}

func (e *subAPIEnv) ipReq(ips ...string) models.SubKeyIPUpdateRequest {
	return models.SubKeyIPUpdateRequest{MasterKeyID: e.ids["m1"], Email: "sub1@example.com", Ref: subKeyRef(testFullKey),
		ExpectedRestrict: true, ExpectedIPs: []string{"192.0.2.2", "192.0.2.1"}, Restrict: true, IPs: ips}
}

func limitErr() error {
	return fmt.Errorf("x: %w", &binance.RateLimitError{Host: "api.binance.com", Until: time.Now().Add(time.Minute)})
}

func TestSubIPReplaceAddsBeforeDelete(t *testing.T) {
	wantLog := map[bool]string{
		false: "set true 192.0.2.3|del 192.0.2.2",
		true:  "set true 192.0.2.3|set true 192.0.2.1,192.0.2.3",
	}
	for _, overwrite := range []bool{false, true} {
		env, fake := newWriteEnv(t)
		fake.overwrite = overwrite
		fake.rejectDup = true
		r, err := env.svc.UpdateSubAccountKeyIP(env.ipReq("192.0.2.1", "192.0.2.3"))
		if err != nil || r.Status != models.SubWriteSuccess || !sameStrings(r.IP.IPList, []string{"192.0.2.1", "192.0.2.3"}) || r.IP.Ref == "" {
			t.Fatalf("overwrite=%v %+v %v", overwrite, r, err)
		}
		if strings.Join(fake.log, "|") != wantLog[overwrite] {
			t.Fatalf("overwrite=%v 顺序不对: %v", overwrite, fake.log)
		}
		if overwrite != strings.Contains(r.Message, "覆盖") {
			t.Fatalf("overwrite=%v 提示不对: %s", overwrite, r.Message)
		}
	}
}

func TestSubIPAddOnlyNew(t *testing.T) {
	env, fake := newWriteEnv(t)
	fake.rejectDup = true
	r, err := env.svc.UpdateSubAccountKeyIP(env.ipReq("192.0.2.1", "192.0.2.2", "192.0.2.9"))
	if err != nil || r.Status != models.SubWriteSuccess || strings.Join(fake.log, "|") != "set true 192.0.2.9" ||
		!sameStrings(fake.ips[testFullKey], []string{"192.0.2.1", "192.0.2.2", "192.0.2.9"}) {
		t.Fatalf("%+v %v %v", r, err, fake.log)
	}
}

func TestSubIPOverwriteRestoreFails(t *testing.T) {
	for name, setup := range map[string]func(f *fakeSubBinance){
		"补回报错": func(f *fakeSubBinance) { f.setErrOnCall = 2; f.setErr = errors.New("Binance API 错误 [-9000]: x") },
		"补回限频": func(f *fakeSubBinance) { f.setErrOnCall = 2; f.setErr = limitErr() },
	} {
		env, fake := newWriteEnv(t)
		fake.overwrite = true
		setup(fake)
		r, err := env.svc.UpdateSubAccountKeyIP(env.ipReq("192.0.2.1", "192.0.2.3"))
		if err != nil || r.Status != models.SubWritePartial || !strings.Contains(r.Message, "192.0.2.1") {
			t.Fatalf("%s: %+v %v", name, r, err)
		}
		for _, l := range fake.log {
			if strings.HasPrefix(l, "del") {
				t.Fatalf("%s: 补回失败不应删除: %v", name, fake.log)
			}
		}
	}
}

func TestSubIPOnlyWhatIsNeeded(t *testing.T) {
	for want, ips := range map[string][]string{"del 192.0.2.2": {"192.0.2.1"}, "set true 192.0.2.9": {"192.0.2.1", "192.0.2.2", "192.0.2.9"}, "": {"192.0.2.2", "192.0.2.1"}} {
		env, fake := newWriteEnv(t)
		r, err := env.svc.UpdateSubAccountKeyIP(env.ipReq(ips...))
		if err != nil || r.Status != models.SubWriteSuccess || strings.Join(fake.log, "|") != want {
			t.Fatalf("%v: %+v %v %v", ips, r, err, fake.log)
		}
	}
}

func TestSubIPRejects(t *testing.T) {
	env, fake := newWriteEnv(t)
	for _, ips := range [][]string{{}, {" "}, {"192.0.2.1", "10.0.0.1"}, {"192.0.2.1", "127.0.0.1"}, {"192.0.2.1", "abc"}, {"192.0.2.1", "3.3.3.0/24"}} {
		if _, err := env.svc.UpdateSubAccountKeyIP(env.ipReq(ips...)); err == nil {
			t.Fatalf("应拒绝 %v", ips)
		}
	}
	stale := env.ipReq("192.0.2.1")
	stale.ExpectedIPs = []string{"192.0.2.1"}
	if r, err := env.svc.UpdateSubAccountKeyIP(stale); err != nil || r.Status != models.SubWriteFailed || r.IP == nil || len(r.IP.IPList) != 2 {
		t.Fatalf("现状不一致应拒绝并带回最新: %+v %v", r, err)
	}
	open := env.ipReq()
	open.Restrict = false
	for _, pw := range []string{"", "wrong"} {
		open.Password = pw
		if _, err := env.svc.UpdateSubAccountKeyIP(open); err == nil {
			t.Fatal("密码不对应拒绝")
		}
	}
	if len(fake.log) != 0 {
		t.Fatalf("不应有修改: %v", fake.log)
	}
	open.Password = "pw"
	if r, err := env.svc.UpdateSubAccountKeyIP(open); err != nil || r.Status != models.SubWriteSuccess || r.IP.Restrict {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestSubIPFromUnrestricted(t *testing.T) {
	env, fake := newWriteEnv(t)
	fake.restrict[testFullKey] = false
	req := env.ipReq("192.0.2.5")
	req.ExpectedRestrict = false
	r, err := env.svc.UpdateSubAccountKeyIP(req)
	if err != nil || r.Status != models.SubWriteSuccess || !sameStrings(fake.ips[testFullKey], []string{"192.0.2.5"}) || fake.log[0] != "set true 192.0.2.5" {
		t.Fatalf("%+v %v %v", r, err, fake.log)
	}
}

func TestSubIPFailures(t *testing.T) {
	run := func(setup func(f *fakeSubBinance)) (*models.SubAccountWriteResult, *fakeSubBinance) {
		env, fake := newWriteEnv(t)
		setup(fake)
		r, err := env.svc.UpdateSubAccountKeyIP(env.ipReq("192.0.2.3"))
		if err != nil {
			t.Fatal(err)
		}
		return r, fake
	}
	r, f := run(func(f *fakeSubBinance) { f.ignoreSet = true })
	if r.Status != models.SubWriteFailed || len(f.log) != 1 {
		t.Fatalf("没生效不应删除: %+v %v", r, f.log)
	}
	r, f = run(func(f *fakeSubBinance) { f.setErr = errors.New("Binance API 错误 [-9000]: x") })
	if r.Status != models.SubWriteFailed || len(f.log) != 1 || len(f.ips[testFullKey]) != 2 {
		t.Fatalf("%+v %v", r, f.log)
	}
	r, f = run(func(f *fakeSubBinance) { f.setErr = errors.New("timeout"); f.applyDespiteErr = true })
	if r.Status != models.SubWriteSuccess || !sameStrings(f.ips[testFullKey], []string{"192.0.2.3"}) {
		t.Fatalf("超时但已生效应继续: %+v %v", r, f.log)
	}
	r, _ = run(func(f *fakeSubBinance) { f.ignoreDel = true })
	if r.Status != models.SubWritePartial || !strings.Contains(r.Message, "192.0.2.1") {
		t.Fatalf("%+v", r)
	}
	r, f = run(func(f *fakeSubBinance) { f.delErr = limitErr() })
	if r.Status != models.SubWritePartial || !r.Limited || len(f.ips[testFullKey]) != 3 {
		t.Fatalf("%+v", r)
	}
	r, _ = run(func(f *fakeSubBinance) { f.setErr = limitErr() })
	if r.Status != models.SubWriteFailed || !r.Limited {
		t.Fatalf("%+v", r)
	}
	r, _ = run(func(f *fakeSubBinance) { f.ipErr = errors.New("断网"); f.ipErrAfter = 1 })
	if r.Status != models.SubWriteUnknown {
		t.Fatalf("%+v", r)
	}
	r, f = run(func(f *fakeSubBinance) { f.ipErr = errors.New("断网") })
	if r.Status != models.SubWriteFailed || len(f.log) != 0 {
		t.Fatalf("查不到现状不应修改: %+v", r)
	}
}

func TestSubPermissions(t *testing.T) {
	env, fake := newWriteEnv(t)
	req := models.SubKeyPermUpdateRequest{MasterKeyID: env.ids["m1"], Email: "sub1@example.com", Ref: subKeyRef(testFullKey),
		ExpectedPerms: []string{models.SubKeyPermFutures, models.SubKeyPermFIXReading}, Permissions: []string{models.SubKeyPermSpotMargin}}
	r, err := env.svc.UpdateSubAccountKeyPermissions(req)
	if err != nil || r.Status != models.SubWriteSuccess || strings.Join(fake.keys[0].Permissions, ",") != "fix_reading,spot_margin" {
		t.Fatalf("%+v %v %v", r, err, fake.keys[0])
	}
	if r, _ = env.svc.UpdateSubAccountKeyPermissions(req); r.Status != models.SubWriteFailed || len(fake.log) != 1 {
		t.Fatalf("现状变了应拒绝: %+v", r)
	}
	req.ExpectedPerms = []string{models.SubKeyPermSpotMargin}
	req.Permissions = []string{models.SubKeyPermFIXTrading}
	if _, err := env.svc.UpdateSubAccountKeyPermissions(req); err == nil {
		t.Fatal("FIX 应拒绝")
	}
	req.Permissions = []string{}
	fake.permErr = errors.New("Binance API 错误 [-2015]: x")
	if r, _ = env.svc.UpdateSubAccountKeyPermissions(req); r.Status != models.SubWriteFailed {
		t.Fatalf("%+v", r)
	}
}

func recordExists(t *testing.T, id uint) bool {
	t.Helper()
	var n int64
	if err := database.GetDB().Model(&models.APIKey{}).Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n > 0
}

func isActive(t *testing.T, id uint) bool {
	t.Helper()
	var k models.APIKey
	if err := database.GetDB().First(&k, id).Error; err != nil {
		t.Fatal(err)
	}
	return k.IsActive
}

func TestSubDelete(t *testing.T) {
	env, fake := newWriteEnv(t)
	req := models.SubKeyDeleteRequest{MasterKeyID: env.ids["m1"], Email: "sub1@example.com", Ref: subKeyRef(testFullKey), Tail: testFullKey[60:], Password: "x"}
	if _, err := env.svc.DeleteSubAccountKey(req); err == nil {
		t.Fatal("密码不对应拒绝")
	}
	req.Password, req.Tail = "pw", "zzzz"
	if _, err := env.svc.DeleteSubAccountKey(req); err == nil {
		t.Fatal("尾号不对应拒绝")
	}
	if len(fake.log) != 0 {
		t.Fatal("不应发删除")
	}
	req.Tail = testFullKey[60:]
	fake.dropErr = errors.New("Binance API 错误 [-2015]: x")
	if r, _ := env.svc.DeleteSubAccountKey(req); r.Status != models.SubWriteFailed || !isActive(t, env.ids["s2"]) {
		t.Fatalf("%+v", r)
	}
	fake.dropErr = nil

	var s2 models.APIKey
	if err := database.GetDB().First(&s2, env.ids["s2"]).Error; err != nil {
		t.Fatal(err)
	}
	spare := s2
	spare.ID, spare.AccountName, spare.ParentKeyID = 0, "子1 备用", nil
	if err := database.GetDB().Create(&spare).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Model(&models.APIKey{}).Where("id = ?", spare.ID).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	r, err := env.svc.DeleteSubAccountKey(req)
	if err != nil || r.Status != models.SubWriteSuccess || !r.SyncChanged || !r.LocalChanged {
		t.Fatalf("%+v %v", r, err)
	}
	if recordExists(t, env.ids["s2"]) || recordExists(t, spare.ID) {
		t.Fatal("使用这把 Key 的本地记录(含停用的备用记录)应被删除")
	}
	if !recordExists(t, env.ids["s1"]) || !isActive(t, env.ids["s1"]) {
		t.Fatal("同一账户的其它记录不应受影响")
	}
	if !strings.Contains(r.Message, "已删除本软件记录") {
		t.Fatalf("提示里应说明删除了本地记录: %s", r.Message)
	}
	if _, err := env.svc.DeleteSubAccountKey(req); err == nil {
		t.Fatal("删除后编号应失效")
	}
	if fake.keys[0].APIKey != testOtherKey {
		t.Fatal("删错了")
	}
}

func (e *subAPIEnv) createReq(email, keyType, save string) models.SubKeyCreateRequest {
	return models.SubKeyCreateRequest{MasterKeyID: e.ids["m1"], Email: email, Type: keyType, Name: "new-key",
		Permissions: []string{models.SubKeyPermFutures}, IPs: []string{"192.0.2.3"}, SaveMode: save, AccountName: "新子账户"}
}

func allKeys(t *testing.T) []models.APIKey {
	t.Helper()
	var list []models.APIKey
	if err := database.GetDB().Where("user_id = 1").Order("id").Find(&list).Error; err != nil {
		t.Fatal(err)
	}
	return list
}

func checkNoLeak(t *testing.T, r any, secrets ...string) {
	t.Helper()
	raw, _ := json.Marshal(r)
	var logs []models.OperationLog
	database.GetDB().Find(&logs)
	logText, _ := json.Marshal(logs)
	if len(logs) == 0 {
		t.Fatal("没有写操作日志")
	}
	for _, s := range append(secrets, testNewKey, testFullKey, "PRIVATE KEY") {
		if strings.Contains(string(raw), s) || strings.Contains(string(logText), s) {
			t.Fatalf("泄露: %s", s[:6])
		}
	}
}

func TestSubCreateEd25519SecretWarning(t *testing.T) {
	env, fake := newWriteEnv(t)
	fake.secretForEd25519 = true
	r, err := env.svc.CreateSubAccountKey(env.createReq("sub2@example.com", "ed25519", "new"))
	if err != nil || r.Status != models.SubWritePartial || !strings.Contains(r.Message, "可能是 HMAC") || !r.LocalChanged {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestSubCreateEd25519New(t *testing.T) {
	env, fake := newWriteEnv(t)
	before := len(allKeys(t))
	fake.createHook = func() {
		list := allKeys(t)
		draft := list[len(list)-1]
		if len(list) != before+1 || draft.IsActive || draft.SyncEnabled || draft.WSPrivateKey == "" {
			t.Errorf("发请求前应有停用的草稿: %+v", draft.AccountName)
		}
	}
	r, err := env.svc.CreateSubAccountKey(env.createReq("sub2@example.com", "ed25519", "new"))
	if err != nil || r.Status != models.SubWriteSuccess || !r.LocalChanged || !r.SyncChanged {
		t.Fatalf("%+v %v", r, err)
	}
	if !strings.HasPrefix(fake.lastCreate.PublicKeyPEM, "-----BEGIN PUBLIC KEY-----") || strings.Contains(fake.lastCreate.PublicKeyPEM, "PRIVATE") {
		t.Fatal("公钥不对")
	}
	list := allKeys(t)
	rec := list[len(list)-1]
	if len(list) != before+1 || rec.AccountName != "新子账户" || !rec.IsActive || rec.SubAccountEmail != "sub2@example.com" || rec.APIMode != models.APIModeWebSocket || rec.ParentKeyID == nil || *rec.ParentKeyID != env.ids["m1"] {
		t.Fatalf("%+v", rec)
	}
	_, plain, _ := env.svc.apiKeyService.getPlainCredentials(rec.ID)
	if _, err := binance.ParseEd25519PrivateKeyPEM(plain.WSPrivateKey); err != nil || plain.WSKey != testNewKey {
		t.Fatalf("私钥不可用: %v", err)
	}
	checkNoLeak(t, r, plain.WSPrivateKey)

	if _, err := env.svc.GetSubAccountKeyIP(env.ids["m1"], "sub2@example.com", subKeyRef(testNewKey)); err != nil {
		t.Fatal(err)
	}
}

func TestSubCreateSaveModes(t *testing.T) {
	env, fake := newWriteEnv(t)
	opt, err := env.svc.GetCreateSaveOptions(env.ids["m1"], "sub1@example.com", "", "hmac")
	if err != nil || opt.LocalName != "子1" || strings.Join(opt.Modes, ",") != "spare,replace" {
		t.Fatalf("%+v %v", opt, err)
	}
	if opt, _ = env.svc.GetCreateSaveOptions(env.ids["m1"], "sub2@example.com", "主账户", "hmac"); strings.Join(opt.Modes, ",") != "new,spare" || opt.DefaultName != "主账户 2" {
		t.Fatalf("默认名应避开已有账户: %+v", opt)
	}
	for _, c := range [][2]string{{"sub1@example.com", "new"}, {"sub1@example.com", "attach"}, {"sub2@example.com", "attach"}, {"sub2@example.com", "replace"}, {"sub1@example.com", ""}} {
		if _, err := env.svc.CreateSubAccountKey(env.createReq(c[0], "hmac", c[1])); err == nil {
			t.Fatalf("应拒绝 %v", c)
		}
	}
	dup := env.createReq("sub2@example.com", "hmac", "new")
	dup.AccountName = " 主账户 "
	if _, err := env.svc.CreateSubAccountKey(dup); err == nil {
		t.Fatal("同名账户应拒绝")
	}
	if len(fake.log) != 0 {
		t.Fatalf("不应创建: %v", fake.log)
	}

	r, err := env.svc.CreateSubAccountKey(env.createReq("sub1@example.com", "hmac", "spare"))
	if err != nil || r.Status != models.SubWriteSuccess || r.SyncChanged {
		t.Fatalf("%+v %v", r, err)
	}
	checkNoLeak(t, r, "HMACSECRETVALUE")
	list := allKeys(t)
	spare := list[len(list)-1]
	if spare.IsActive || spare.SyncEnabled || accountGroupName(&spare) == "子1" {
		t.Fatalf("备用应停用且不同组: %+v", spare)
	}
	subs, _ := env.svc.ListSubAccounts(env.ids["m1"])
	if subs[0].LocalName != "子1" {
		t.Fatalf("备用不应盖掉启用的账户: %+v", subs[0])
	}

	fake.keys = fake.keys[:2]
	r, err = env.svc.CreateSubAccountKey(env.createReq("sub1@example.com", "hmac", "replace"))
	if err != nil || r.Status != models.SubWriteSuccess || !r.SyncChanged {
		t.Fatalf("%+v %v", r, err)
	}
	_, plain, _ := env.svc.apiKeyService.getPlainCredentials(env.ids["s1"])
	if plain.APIKey != testNewKey || plain.SecretKey != "HMACSECRETVALUE" || !isActive(t, env.ids["s1"]) {
		t.Fatal("没有替换")
	}
	list = allKeys(t)
	old := list[len(list)-1]
	_, oldPlain, _ := env.svc.apiKeyService.getPlainCredentials(old.ID)
	if old.IsActive || oldPlain.APIKey != "x" || oldPlain.SecretKey != "secret" || accountGroupName(&old) == "子1" {
		t.Fatalf("旧密钥没有保留: %+v", old.AccountName)
	}
	if other := isActive(t, env.ids["s2"]); !other {
		t.Fatal("WS 记录不应受影响")
	}
}

func TestSubCreateAttach(t *testing.T) {
	env, _ := newWriteEnv(t)
	database.GetDB().Unscoped().Delete(&models.APIKey{}, env.ids["s2"])
	r, err := env.svc.CreateSubAccountKey(env.createReq("sub1@example.com", "ed25519", "attach"))
	list := allKeys(t)
	rec := list[len(list)-1]
	if err != nil || r.Status != models.SubWriteSuccess || rec.AccountName != "子1" || rec.Label != "子" || !rec.IsActive || *rec.ParentKeyID != env.ids["m2"] {
		t.Fatalf("%+v %v %+v", r, err, rec)
	}
}

func TestSubCreateRejectsInput(t *testing.T) {
	env, fake := newWriteEnv(t)
	base := env.createReq("sub2@example.com", "hmac", "new")
	for i, change := range []func(r *models.SubKeyCreateRequest){
		func(r *models.SubKeyCreateRequest) { r.Name = " " },
		func(r *models.SubKeyCreateRequest) { r.Name = strings.Repeat("a", 21) },
		func(r *models.SubKeyCreateRequest) { r.Name = "WS" },
		func(r *models.SubKeyCreateRequest) { r.IPs = nil },
		func(r *models.SubKeyCreateRequest) { r.IPs = []string{"192.168.1.1"} },
		func(r *models.SubKeyCreateRequest) { r.Type = "rsa" },
		func(r *models.SubKeyCreateRequest) { r.Permissions = []string{"withdraw"} },
		func(r *models.SubKeyCreateRequest) { r.Email = "evil@example.com" },
		func(r *models.SubKeyCreateRequest) { r.AccountName = "" },
	} {
		req := base
		change(&req)
		if _, err := env.svc.CreateSubAccountKey(req); err == nil {
			t.Fatalf("第 %d 项应拒绝", i)
		}
	}

	database.GetDB().Model(&models.APIKey{}).Where("1 = 1").Update("api_key", "00ff")
	if _, err := env.svc.CreateSubAccountKey(base); err == nil {
		t.Fatal("密码不匹配应拒绝")
	}
	if len(fake.log) != 0 {
		t.Fatalf("不应创建: %v", fake.log)
	}
}

func TestSubCreateFailures(t *testing.T) {
	run := func(keyType string, setup func(f *fakeSubBinance)) (*models.SubAccountWriteResult, int) {
		env, fake := newWriteEnv(t)
		before := len(allKeys(t))
		setup(fake)
		r, err := env.svc.CreateSubAccountKey(env.createReq("sub2@example.com", keyType, "new"))
		if err != nil {
			t.Fatal(err)
		}
		return r, len(allKeys(t)) - before
	}
	r, added := run("ed25519", func(f *fakeSubBinance) { f.createErr = errors.New("Binance API 错误 [-9000]: x") })
	if r.Status != models.SubWriteFailed || added != 0 {
		t.Fatalf("%+v %d", r, added)
	}
	r, added = run("ed25519", func(f *fakeSubBinance) { f.createErr = limitErr() })
	if r.Status != models.SubWriteFailed || !r.Limited || added != 0 {
		t.Fatalf("%+v %d", r, added)
	}
	r, added = run("ed25519", func(f *fakeSubBinance) { f.createErr = errors.New("timeout"); f.applyDespiteErr = true })
	if r.Status != models.SubWriteSuccess || added != 1 {
		t.Fatalf("%+v %d", r, added)
	}
	r, added = run("hmac", func(f *fakeSubBinance) { f.createErr = errors.New("timeout"); f.applyDespiteErr = true })
	if r.Status != models.SubWritePartial || added != 0 || !strings.Contains(r.Message, "重新创建") {
		t.Fatalf("%+v %d", r, added)
	}
	for _, e := range []string{"timeout", "Binance API 错误 [-1007]: Timeout"} {
		r, added = run("ed25519", func(f *fakeSubBinance) { f.createErr = errors.New(e) })
		if r.Status != models.SubWriteUnknown || added != 1 || !strings.Contains(r.Message, "创建中") {
			t.Fatalf("结果不明应保留草稿: %+v %d", r, added)
		}
	}
	r, added = run("ed25519", func(f *fakeSubBinance) {
		f.createErr = errors.New("timeout")
		f.createHook = func() { f.listErr = errors.New("断网") }
	})
	if r.Status != models.SubWriteUnknown || added != 1 {
		t.Fatalf("%+v %d", r, added)
	}
	r, added = run("hmac", func(f *fakeSubBinance) { f.secret = "" })
	if r.Status != models.SubWritePartial || added != 0 {
		t.Fatalf("没有 Secret: %+v %d", r, added)
	}
}

func TestSubCreateRetrySave(t *testing.T) {
	env, fake := newWriteEnv(t)

	fake.createHook = func() { database.GetDB().Unscoped().Delete(&models.APIKey{}, env.ids["s1"]) }
	r, err := env.svc.CreateSubAccountKey(env.createReq("sub1@example.com", "hmac", "replace"))
	if err != nil || r.Status != models.SubWritePartial || r.PendingID == "" {
		t.Fatalf("%+v %v", r, err)
	}
	checkNoLeak(t, r, "HMACSECRETVALUE")
	r2, err := env.svc.RetrySaveCreatedKey(r.PendingID)
	if err != nil || r2.Status != models.SubWriteSuccess {
		t.Fatalf("%+v %v", r2, err)
	}
	list := allKeys(t)
	rec := list[len(list)-1]
	_, plain, _ := env.svc.apiKeyService.getPlainCredentials(rec.ID)
	if rec.IsActive || plain.SecretKey != "HMACSECRETVALUE" {
		t.Fatalf("%+v", rec)
	}
	if _, err := env.svc.RetrySaveCreatedKey(r.PendingID); err == nil {
		t.Fatal("保存成功后编号应失效")
	}
}

func TestSubIPBudgetFailFast(t *testing.T) {
	env, fake := newWriteEnv(t)
	env.svc.localLimit = true

	name := fmt.Sprintf("%d|%s", env.ids["m1"], subAPIEndpointIP)
	env.svc.mu.Lock()
	env.svc.callTimes[name] = nil
	start := time.Now().Add(-10 * time.Second)
	for i := 0; i < subAPIMaxPerWindow-2; i++ {
		env.svc.callTimes[name] = append(env.svc.callTimes[name], start)
	}
	env.svc.mu.Unlock()
	queriesBefore := fake.ipQueries

	began := time.Now()
	r, err := env.svc.UpdateSubAccountKeyIP(env.ipReq("192.0.2.1"))
	if err != nil || r.Status != models.SubWriteFailed || !r.Limited || !strings.Contains(r.Message, "本软件限速") || !strings.Contains(r.Message, "秒后再试") {
		t.Fatalf("应直接返回被限频: %+v %v", r, err)
	}
	if time.Since(began) > time.Second {
		t.Fatalf("不应排队等待,用了 %v", time.Since(began))
	}
	if len(fake.log) != 0 || fake.ipQueries != queriesBefore {
		t.Fatalf("不应发出任何请求: %v 查询 %d→%d", fake.log, queriesBefore, fake.ipQueries)
	}

	env.svc.mu.Lock()
	env.svc.callTimes[name] = nil
	env.svc.mu.Unlock()
	if r, err := env.svc.UpdateSubAccountKeyIP(env.ipReq("192.0.2.1")); err != nil || r.Status != models.SubWriteSuccess {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestSubFreeSlots(t *testing.T) {
	env := newSubAPIEnv(t)
	svc := env.svc
	svc.window = time.Minute
	now := time.Now()
	times := make([]time.Time, 0, subAPIMaxPerWindow)
	for i := 0; i < subAPIMaxPerWindow; i++ {

		times = append(times, now.Add(-time.Duration(59-i)*time.Second))
	}
	svc.callTimes["7|ip"] = times
	free, wait := svc.freeSlots(7, "ip", 3)

	if free != 0 || wait < 2*time.Second || wait > 4*time.Second {
		t.Fatalf("free=%d wait=%v", free, wait)
	}
	if free, wait := svc.freeSlots(7, "ip-set", 2); free != subAPIMaxPerWindow || wait != 0 {
		t.Fatalf("没用过的接口应全空: %d %v", free, wait)
	}
}
