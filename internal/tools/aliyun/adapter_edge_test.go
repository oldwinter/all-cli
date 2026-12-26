package aliyun

import (
	"context"
	"strings"
	"testing"

	"github.com/oldwinter/all-cli/internal/execx"
)

func TestParseConfigureListKeepsProfileNamesWithHeaderPrefix(t *testing.T) {
	stdout := `Profile   | Credential | Valid | Region | Language
--------- | ---------- | ----- | ------ | --------
ProfileProd | AK:*** | Valid | us-east-1 | en
`
	profiles, warnings, errs, err := parseConfigureList(stdout)
	if err != nil || len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("parseConfigureList() diagnostics = %#v %#v %v", warnings, errs, err)
	}
	if len(profiles) != 1 || profiles[0].Name != "ProfileProd" {
		t.Fatalf("profile row sharing the header prefix was dropped: %#v", profiles)
	}
}

func TestAdapterCurrentRespectsProfileEnvOverride(t *testing.T) {
	t.Setenv("ALIBABACLOUD_PROFILE", "")
	t.Setenv("ALIBABA_CLOUD_PROFILE", "staging")
	t.Setenv("ALICLOUD_PROFILE", "")

	a := New(fakeRunner{
		results: map[string]execx.CmdResult{
			"aliyun configure list": {
				Stdout: `Profile   | Credential         | Valid | Region      | Language
--------- | ------------------ | ----- | ----------- | --------
default * | AK:***6ps          | Valid | cn-hangzhou | zh
staging   | AK:***123          | Valid | cn-shanghai | en
`,
			},
		},
	})

	cur, warnings, errs, err := a.Current(context.Background())
	if err != nil || len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("Current() diagnostics = %#v %#v %v", warnings, errs, err)
	}
	if cur["profile"] != "staging" || cur["region"] != "cn-shanghai" || cur["language"] != "en" {
		t.Fatalf("Current() = %#v, want staging profile fields", cur)
	}
}

func TestAdapterCurrentWarnsWhenEnvProfileMissingFromConfig(t *testing.T) {
	t.Setenv("ALIBABACLOUD_PROFILE", "")
	t.Setenv("ALIBABA_CLOUD_PROFILE", "ghost")
	t.Setenv("ALICLOUD_PROFILE", "")

	a := New(fakeRunner{
		results: map[string]execx.CmdResult{
			"aliyun configure list": {
				Stdout: `Profile   | Credential | Valid | Region | Language
--------- | ---------- | ----- | ------ | --------
default * | AK:***6ps  | Valid | cn-hangzhou | zh
`,
			},
		},
	})

	cur, warnings, errs, err := a.Current(context.Background())
	if err != nil || len(errs) != 0 {
		t.Fatalf("Current() err = %v errs = %#v", err, errs)
	}
	if cur["profile"] != "ghost" {
		t.Fatalf("Current() = %#v, want profile ghost", cur)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], `environment profile "ghost" not found`) {
		t.Fatalf("unexpected warnings: %#v", warnings)
	}
}
