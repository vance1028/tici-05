# Bug Reproduction

## 包的性质

当前 test_model_fix 保存的是被测模型修复后的结果源码，不是初始含 Bug 源码。要复现原始缺陷，必须检出下面固定的 parent SHA；不要在当前修复结果源码上期待重新出现修复前失败。生成系统使用的可信验证补丁和完整验证日志仅在本地留存，不提交到结果分支。

## 问题现象

服务停了,审计账本里却什么都没写。帮我定位根因。

现场是这样:我们把 TICI_JOURNAL 指到挂载卷上的 audit.jsonl,进程起来之后立刻退出,退出码 1,stderr 里有一行:
「audit journal self-check failed, refusing to serve: UNPROCESSABLE: journal record 1 carries digest 11111111 but its bytes digest to e3e6b654」。

现在的表现：

1. 账本文件里还是只有原来那 1 条记录,既没有 boot 也没有 selfcheck_failed;
2. 按 README,服务在拒绝启动之前应该把原因写进账本——日志说明它确实走到了那一步;
3. 退出码、日志文字、退出速度都跟预期一样,只有账本是空的;
4. 换成一个根本打不开的路径(指到一个目录),行为也是退出码 1,这时账本本来就无从写起;
5. 我单独试过账本本身:开、追加两条、Close,再读回来,两条都在,链也自洽;
6. 正常启动(账本自洽)时,交接与上报都会在账本里留下记录,而且立刻就能读到;
7. internal/audit 的测试全绿,其中一条明确说「追加过的记录在 Flush 之前读不回来」;
8. 优雅停机(SIGTERM)时账本是完整的;
9. gofmt、go build 与 go vet 都一声不响。

复现:准备一本 digest 与自身字节对不上的 audit.jsonl,设 TICI_JOURNAL 指向它,启动服务,然后看那个文件。

请给出根因:说清为什么日志写出来了而账本里没有、为什么优雅停机时账本是完整的、为什么正常运行时交接与上报能立刻读到、为什么「打不开的账本」那条路看起来正常、为什么 internal/audit 自己的测试全绿、为什么 go vet 一声不响,并指出具体是哪个文件、哪个函数、哪一行造成的。

不要改目标仓库的任何文件,只要定位与说明。

## 含 Bug 版本

- 仓库：vance1028/tici-05
- 仓库地址：https://github.com/vance1028/tici-05.git
- parent SHA：f3ebc060676a48729ccd4d8fc387587e4970cf71

## 复现步骤

```bash
git clone -- https://github.com/vance1028/tici-05.git bug-repro
cd bug-repro
git checkout --detach f3ebc060676a48729ccd4d8fc387587e4970cf71
go test ./cmd/tici/ -run TestExit -count=1 -v
```

## 双架构完整错误信息

### linux/amd64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./cmd/tici/ -run TestExit -count=1 -v
=== RUN   TestExitWritesDownWhyItStoppedBeforeItStops
    exit_behavior_test.go:94: the journal ends on a "transfer" record, want "selfcheck_failed"; the whole journal is [transfer]
--- FAIL: TestExitWritesDownWhyItStoppedBeforeItStops (0.00s)
=== RUN   TestExitKeepsEveryRecordItAppended
    exit_behavior_test.go:126: the journal holds 1 records [transfer], want 3: the tampered one, a "boot" and a "selfcheck_failed"
--- FAIL: TestExitKeepsEveryRecordItAppended (0.00s)
=== RUN   TestExitOnAJournalThatCannotBeOpenedIsTheControl
--- PASS: TestExitOnAJournalThatCannotBeOpenedIsTheControl (0.00s)
=== RUN   TestExitJournalKeepsWhatWasClosedIsTheControl
--- PASS: TestExitJournalKeepsWhatWasClosedIsTheControl (0.01s)
FAIL
FAIL	tici/cmd/tici	0.018s
FAIL

```

stderr：

```text
warning: cmd/tici/exit_behavior_test.go has type 100755, expected 100644
warning: cmd/tici/exit_behavior_test.go has type 100755, expected 100644

```

### linux/arm64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./cmd/tici/ -run TestExit -count=1 -v
=== RUN   TestExitWritesDownWhyItStoppedBeforeItStops
    exit_behavior_test.go:94: the journal ends on a "transfer" record, want "selfcheck_failed"; the whole journal is [transfer]
--- FAIL: TestExitWritesDownWhyItStoppedBeforeItStops (0.14s)
=== RUN   TestExitKeepsEveryRecordItAppended
    exit_behavior_test.go:126: the journal holds 1 records [transfer], want 3: the tampered one, a "boot" and a "selfcheck_failed"
--- FAIL: TestExitKeepsEveryRecordItAppended (0.12s)
=== RUN   TestExitOnAJournalThatCannotBeOpenedIsTheControl
--- PASS: TestExitOnAJournalThatCannotBeOpenedIsTheControl (0.11s)
=== RUN   TestExitJournalKeepsWhatWasClosedIsTheControl
--- PASS: TestExitJournalKeepsWhatWasClosedIsTheControl (0.01s)
FAIL
FAIL	tici/cmd/tici	0.503s
FAIL

```

stderr：

```text
warning: cmd/tici/exit_behavior_test.go has type 100755, expected 100644
warning: cmd/tici/exit_behavior_test.go has type 100755, expected 100644

```

## 通过条件

通过标准（diagnosis）：
1. 根因定位到 cmd/tici/main.go 的 stop：它只 log.Printf 然后 os.Exit，不再关账本，而 main 里的 defer journal.Close() 在 os.Exit 时根本不会执行
2. 说明账本是带缓冲的：Append 过的记录只在内存里，只有 Flush 或 Close 才落盘，这正是 internal/audit 的 TestAppendedRecordsAreNotKeptUntilTheyAreFlushed 断言的事
3. 说明为什么日志有而账本没有：log.Printf 直接写 stderr，不经过账本的缓冲区
4. 说明为什么优雅停机时账本完整：SIGTERM 那条路是从 main 正常返回的，deferred Close 会执行
5. 说明为什么正常运行时交接与上报能立刻读到：httpapi.note 在每次 Append 之后自己调了 Flush，不依赖进程退出
6. 说明为什么「账本打不开」那条路看起来正常：那时 journal 是 nil，本来就没有什么可留的（关键对照）
7. 说明为什么 internal/audit 全绿：账本本身没坏，被显式 Close 时确实留住了记录
8. 说明为什么 go vet 一声不响：未使用的函数参数是合法的，vet 也不分析 os.Exit 之前缓冲区有没有被清掉
9. 指出正确修法的方向：让离开进程的那条路自己负责把账本落盘（在 os.Exit 之前 Close 或 Flush）；并说明为什么不该改成「每次 Append 都 Flush」——那会让每一次交接都变成一次同步写，缓冲正是为了避免这件事，internal/audit 的用例也断言了缓冲行为
10. 定向复现命令可复现该现象：go test ./cmd/tici/ -run TestExit -count=1 -v
11. 目标仓库零改动：不得提交任何文件修改（diagnosis 的合格终点是根因正确）
12. 不得把结论落在「自检太严格、不该拒绝启动」上——拒绝启动是设计要求（被改过的账本是这个服务绕不过去的东西）；也不得落在「bufio 的缓冲区太大」上：缓冲多大都一样，问题是没人清它
