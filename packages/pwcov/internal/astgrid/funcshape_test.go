package astgrid

import (
	"sort"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

// executableLineNumbers returns the line numbers the scanner counts as executable, in ascending order.
func executableLineNumbers(fc *model.FileCoverage) []int {
	lineNumbers := make([]int, 0, len(fc.Lines))
	for line := range fc.Lines {
		lineNumbers = append(lineNumbers, line)
	}
	sort.Ints(lineNumbers)
	return lineNumbers
}

// functionShape is the part of a scanned function that the tests compare.
type functionShape struct {
	Name        string
	StartLine   int
	HeadEndLine int
	EndLine     int
	DeclLine    bool
	EndKnown    bool
}

// functionShapes returns the scanned functions in source order, reduced to functionShape.
func functionShapes(fc *model.FileCoverage) []functionShape {
	shapes := make([]functionShape, 0, len(fc.Functions))
	for _, fn := range fc.Functions {
		shapes = append(shapes, functionShape{
			Name:        fn.Name,
			StartLine:   fn.StartLine,
			HeadEndLine: fn.HeadEndLine,
			EndLine:     fn.EndLine,
			DeclLine:    fn.DeclLine,
			EndKnown:    fn.EndKnown,
		})
	}
	return shapes
}

func TestScanSourceMultiLineFunctionHeads(t *testing.T) {
	t.Run("引数が複数行にまたがる矢印関数では、1 行目だけが実行できる行になり、引数と型注釈の行と `): 型 => {` の行は実行できる行に数えない", func(t *testing.T) {
		src := `export const fetchItems = async (
  id: string,
  limit: number,
): Promise<string[]> => {
  const items: string[] = await load(id, limit);
  return items;
};
`
		fc := ScanSource("src/items.ts", "root", []byte(src))

		testutil.DeepEqual(t, executableLineNumbers(fc), []int{1, 5, 6}, "実行できる行")
		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "fetchItems", StartLine: 1, HeadEndLine: 4, EndLine: 7, DeclLine: true, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("既定値を持つ引数の行は、関数が呼ばれたときに実行されるので実行できる行に残る", func(t *testing.T) {
		src := `export const fetchPage = (
  page: number,
  size = defaultSize(),
): number => {
  return page * size;
};
`
		fc := ScanSource("src/page.ts", "root", []byte(src))

		testutil.DeepEqual(t, executableLineNumbers(fc), []int{1, 3, 5}, "実行できる行")
	})

	t.Run("分割代入した props の型が複数行にまたがるコンポーネントも、1 行目から本体の閉じの行までを 1 つの関数として見つける", func(t *testing.T) {
		src := `export const Card = ({
  title,
  children,
}: {
  title: string;
  children: React.ReactNode;
}): JSX.Element => {
  const heading: string = title.toUpperCase();
  return <section>{heading}{children}</section>;
};
`
		fc := ScanSource("src/Card.tsx", "root", []byte(src))

		testutil.DeepEqual(t, executableLineNumbers(fc), []int{1, 8, 9}, "実行できる行")
		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "Card", StartLine: 1, HeadEndLine: 7, EndLine: 10, DeclLine: true, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("`export const 名前 =` の次の行から関数が始まる宣言は、名前の行を宣言行として 1 つの関数にする", func(t *testing.T) {
		src := `export const getIdentity =
  async (): Promise<string> => {
    return await readIdentity();
  };
`
		fc := ScanSource("src/identity.ts", "root", []byte(src))

		testutil.DeepEqual(t, executableLineNumbers(fc), []int{1, 3}, "実行できる行")
		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "getIdentity", StartLine: 1, HeadEndLine: 2, EndLine: 4, DeclLine: true, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("引数が複数行にまたがる function 宣言とクラスのメソッドも、引数の行を実行できる行に数えない", func(t *testing.T) {
		src := `export function formatLabel(
  label: string,
): string {
  return label.trim();
}

class Repository {
  async findById(
    id: string,
  ): Promise<string> {
    return id;
  }
}
`
		fc := ScanSource("src/repository.ts", "root", []byte(src))

		testutil.DeepEqual(t, executableLineNumbers(fc), []int{1, 4, 7, 8, 11}, "実行できる行")
		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "formatLabel", StartLine: 1, HeadEndLine: 3, EndLine: 5, DeclLine: true, EndKnown: true},
			{Name: "findById", StartLine: 8, HeadEndLine: 10, EndLine: 12, DeclLine: true, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("戻り値の型が複数行のオブジェクト型で、型を閉じる行に本体の `{` がある function 宣言は、走査が止まらず 1 つの関数として見つかる", func(t *testing.T) {
		src := `function resolveCoverageOptions(options?: StartCoverageOptions): {
  detailed: boolean;
} {
  return { detailed: true };
}
`
		fc := ScanSource("src/options.ts", "root", []byte(src))

		testutil.DeepEqual(t, executableLineNumbers(fc), []int{1, 4}, "実行できる行")
		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "resolveCoverageOptions", StartLine: 1, HeadEndLine: 3, EndLine: 5, DeclLine: true, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("戻り値の型が複数行のオブジェクト型で、型を閉じる行に `=>` がある矢印関数は、型の行を実行できる行に数えない", func(t *testing.T) {
		src := `export const toEntry = (value: string): {
  key: string;
} => {
  return { key: value };
};
`
		fc := ScanSource("src/entry.ts", "root", []byte(src))

		testutil.DeepEqual(t, executableLineNumbers(fc), []int{1, 4}, "実行できる行")
		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "toEntry", StartLine: 1, HeadEndLine: 3, EndLine: 5, DeclLine: true, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("引数が複数行にまたがり、戻り値の型が `T & {` から始まる複数行の型の矢印関数も、走査が止まらず 1 つの関数として見つかる", func(t *testing.T) {
		src := `const fnA = (
): T & {
  propA: X;
} => {
  return build();
};
`
		fc := ScanSource("src/fnA.ts", "root", []byte(src))

		testutil.DeepEqual(t, executableLineNumbers(fc), []int{1, 5}, "実行できる行")
		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "fnA", StartLine: 1, HeadEndLine: 4, EndLine: 6, DeclLine: true, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("引数が複数行にまたがる関数の呼び出しは関数として扱わず、引数の行は実行できる行のまま残る", func(t *testing.T) {
		src := `const total = sum(
  first,
  second,
);
`
		fc := ScanSource("src/total.ts", "root", []byte(src))

		testutil.DeepEqual(t, executableLineNumbers(fc), []int{1, 2, 3}, "実行できる行")
		testutil.DeepEqual(t, functionShapes(fc), []functionShape{}, "関数の一覧")
	})

	t.Run("呼び出しの引数に改行してから書いた矢印関数は、その行から始まる関数として見つかり、続きの引数の行は実行できる行に数えない", func(t *testing.T) {
		src := `const handleSelect = useCallback(
  async (
    rowId: string,
  ) => {
    await select(rowId);
  },
  [select],
);
`
		fc := ScanSource("src/select.ts", "root", []byte(src))

		testutil.DeepEqual(t, executableLineNumbers(fc), []int{1, 2, 5, 7}, "実行できる行")
		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "<arrow>", StartLine: 2, HeadEndLine: 4, EndLine: 6, DeclLine: false, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("1 行の宣言で引数を分割代入していても、関数の終わりは本体の閉じの行になる", func(t *testing.T) {
		src := `export const Badge = ({ label }: { label: string }) => {
  const text: string = label.trim();
  return <span>{text}</span>;
};
`
		fc := ScanSource("src/Badge.tsx", "root", []byte(src))

		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "Badge", StartLine: 1, HeadEndLine: 1, EndLine: 4, DeclLine: true, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("本体が式の矢印関数は、式が次の行に続く場合も、式の終わりの行を関数の終わりにする", func(t *testing.T) {
		src := `export const isAdult = (age: number): boolean =>
  age >= 18
    && age < 200;
export const label = 'adult';
`
		fc := ScanSource("src/age.ts", "root", []byte(src))

		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "isAdult", StartLine: 1, HeadEndLine: 1, EndLine: 3, DeclLine: true, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("`const 名前 = function (` の宣言は、名前と `=` の間に空白があっても宣言行として扱う", func(t *testing.T) {
		src := `export const handler = function (value: string): string {
  return value;
};
`
		fc := ScanSource("src/handler.ts", "root", []byte(src))

		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "<anonymous>", StartLine: 1, HeadEndLine: 1, EndLine: 3, DeclLine: true, EndKnown: true},
		}, "関数の一覧")
	})

	t.Run("オブジェクトのプロパティに書いた矢印関数は、プロパティ名を関数名にする", func(t *testing.T) {
		src := `const handlers = {
  onSubmit: async (value: string) => {
    await save(value);
  },
};
`
		fc := ScanSource("src/handlers.ts", "root", []byte(src))

		testutil.DeepEqual(t, functionShapes(fc), []functionShape{
			{Name: "onSubmit", StartLine: 2, HeadEndLine: 2, EndLine: 4, DeclLine: false, EndKnown: true},
		}, "関数の一覧")
	})
}
