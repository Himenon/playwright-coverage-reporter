package routes

import (
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

func TestDiscoverNextRoutes(t *testing.T) {
	t.Run("Next.js のファイル規約から、画面のパターンと API のパターンを読み取る", func(t *testing.T) {
		var defs []model.RouteDef = DiscoverNextRoutes([]string{
			"apps/web/src/app/page.tsx",
			"apps/web/src/app/(shop)/items/[id]/page.tsx",
			"apps/web/src/app/api/items/route.ts",
			"apps/web/src/app/_private/page.tsx",
			"apps/web/src/components/app/page.tsx",
			"apps/admin/pages/index.tsx",
			"apps/admin/pages/users/[userId].tsx",
			"apps/admin/pages/api/health.ts",
			"apps/admin/pages/_app.tsx",
		}, []string{"apps/web", "apps/admin"})

		testutil.DeepEqual(t, defs, []model.RouteDef{
			{Kind: model.RouteKindAPI, Pattern: "/api/health", SourceFile: "apps/admin/pages/api/health.ts"},
			{Kind: model.RouteKindAPI, Pattern: "/api/items", SourceFile: "apps/web/src/app/api/items/route.ts"},
			{Kind: model.RouteKindPage, Pattern: "/", SourceFile: "apps/admin/pages/index.tsx"},
			{Kind: model.RouteKindPage, Pattern: "/items/[id]", SourceFile: "apps/web/src/app/(shop)/items/[id]/page.tsx"},
			{Kind: model.RouteKindPage, Pattern: "/users/[userId]", SourceFile: "apps/admin/pages/users/[userId].tsx"},
		}, "読み取った画面と API の定義")
	})
}

func TestMatcherResolve(t *testing.T) {
	var defs []model.RouteDef = []model.RouteDef{
		{Kind: model.RouteKindPage, Pattern: "/items/[id]", SourceFile: "app/items/[id]/page.tsx"},
		{Kind: model.RouteKindPage, Pattern: "/items/new", SourceFile: "app/items/new/page.tsx"},
		{Kind: model.RouteKindPage, Pattern: "/docs/[...slug]", SourceFile: "app/docs/[...slug]/page.tsx"},
	}
	var matcher *Matcher = NewMatcher(defs, model.RouteKindPage)

	t.Run("ID を含む URL は、定義済みの画面のパターンへ置き換わる", func(t *testing.T) {
		var pattern, source string = matcher.Resolve("http://localhost:3000/items/123?tab=reviews#top")
		testutil.Equal(t, pattern, "/items/[id]", "画面のパターン")
		testutil.Equal(t, source, "app/items/[id]/page.tsx", "画面のソースファイル")
	})

	t.Run("固定の文字列で定義した画面は、ID の画面より優先される", func(t *testing.T) {
		var pattern, _ string = matcher.Resolve("/items/new")
		testutil.Equal(t, pattern, "/items/new", "画面のパターン")
	})

	t.Run("残りのパスをすべて受ける画面は、2 階層以上の URL にも一致する", func(t *testing.T) {
		var pattern, _ string = matcher.Resolve("/docs/guide/install/")
		testutil.Equal(t, pattern, "/docs/[...slug]", "画面のパターン")
	})

	t.Run("定義にない URL は、数字だけの部分と UUID の部分が [id] に置き換わる", func(t *testing.T) {
		var pattern, source string = matcher.Resolve("/orders/42/receipts/3f2504e0-4f89-11d3-9a0c-0305e82c3301")
		testutil.Equal(t, pattern, "/orders/[id]/receipts/[id]", "画面のパターン")
		testutil.Equal(t, source, "", "画面のソースファイル")
	})

	t.Run("定義にない URL のうち、単語だけの部分はそのまま残る", func(t *testing.T) {
		var pattern, _ string = matcher.Resolve("/settings/profile")
		testutil.Equal(t, pattern, "/settings/profile", "画面のパターン")
	})
}
