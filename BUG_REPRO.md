# Bug Reproduction

## 包的性质

当前 test_model_fix 保存的是被测模型修复后的结果源码，不是初始含 Bug 源码。要复现原始缺陷，必须检出下面固定的 parent SHA；不要在当前修复结果源码上期待重新出现修复前失败。生成系统使用的可信验证补丁和完整验证日志仅在本地留存，不提交到结果分支。

## 问题现象

只要带上 Idempotency-Key，写接口就直接断连：curl 报 empty reply from server，服务端日志里是一段 panic 栈；同一个接口不带这个头就完全正常。帮我定位根因。

现在的表现：

1. POST /api/inspections 带 Idempotency-Key → 连接被关掉，没有响应；
2. 不带这个头的同一个请求 → 201，正常建出巡检任务；
3. 四个支持幂等的端点（创建巡检、上报、派单、发起电网操作）带键全都一样；
4. 所有 GET 接口、以及不带键的写接口都完全正常；
5. 服务进程没有退出，GET /health 一直是 200，后续请求也照常处理；
6. 服务端日志里那段 panic 说的是一次接口类型断言失败：拿到的是 nil，而不是期望的那个类型；
7. 上游自带的 TestIdempotencyCachesCreateResponse 红了，其余不带键的 HTTP 测试全绿；
8. internal/domain 与 internal/service 全绿；
9. go build 与 go vet 都一声不响。

复现：POST /api/inspections 带上任意一个 Idempotency-Key。

请给出根因：说清为什么不带这个头就一切正常、为什么四个端点表现一致、为什么每一次带键的请求都失败而不是偶尔失败、为什么进程没有被这次 panic 带走、为什么 go vet 一声不响，并指出具体是哪个文件、哪个函数、哪一行造成的。

不要改目标仓库的任何文件，只要定位与说明。

## 含 Bug 版本

- 仓库：vance1028/batteryops-05
- 仓库地址：https://github.com/vance1028/batteryops-05.git
- parent SHA：1f5cb047b24a48ad716454137c30fb807f84b16a

## 复现步骤

```bash
git clone -- https://github.com/vance1028/batteryops-05.git bug-repro
cd bug-repro
git checkout --detach 1f5cb047b24a48ad716454137c30fb807f84b16a
go test ./internal/httpapi/ -run TestIdemRecorder -count=1 -v
```

## 双架构完整错误信息

### linux/amd64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/httpapi/ -run TestIdemRecorder -count=1 -v
=== RUN   TestIdemRecorderIsNotNeededWithoutAKey
--- PASS: TestIdemRecorderIsNotNeededWithoutAKey (0.00s)
=== RUN   TestIdemRecorderRecordsTheFirstKeyedRequest
2026/08/17 06:45:09 http: panic serving 127.0.0.1:54834: interface conversion: interface {} is nil, not *httpapi.recorder
goroutine 13 [running]:
net/http.(*conn).serve.func1()
	/usr/local/go/src/net/http/server.go:1897 +0xbd
panic({0x7a91c0?, 0x2f045f78e090?})
	/usr/local/go/src/runtime/panic.go:860 +0x13a
batteryops/internal/httpapi.getRecorder()
	/app/internal/httpapi/api.go:469 +0x90
batteryops/internal/httpapi.(*Server).routes.(*Server).idempotent.func1({0x842cd0, 0x2f045f7a2000}, 0x2f045f62c140)
	/app/internal/httpapi/api.go:455 +0x18a
net/http.HandlerFunc.ServeHTTP(0x2f045f746240?, {0x842cd0?, 0x2f045f7a2000?}, 0x2f045f5c2b00?)
	/usr/local/go/src/net/http/server.go:2284 +0x29
net/http.(*ServeMux).ServeHTTP(0x2f045f5c2ae0?, {0x842cd0, 0x2f045f7a2000}, 0x2f045f62c140)
	/usr/local/go/src/net/http/server.go:2826 +0x1c7
batteryops/internal/httpapi.(*Server).ServeHTTP(0x423dc5?, {0x842cd0?, 0x2f045f7a2000?}, 0x2f045f7a2001?)
	/app/internal/httpapi/api.go:34 +0x25
net/http.serverHandler.ServeHTTP({0x841908?}, {0x842cd0?, 0x2f045f7a2000?}, 0x1?)
	/usr/local/go/src/net/http/server.go:3309 +0x8e
net/http.(*conn).serve(0x2f045f6bc360, {0x8432d0, 0x2f045f614330})
	/usr/local/go/src/net/http/server.go:2067 +0x690
created by net/http.(*Server).Serve in goroutine 36
	/usr/local/go/src/net/http/server.go:3462 +0x485
    idempotency_behavior_test.go:136: do request: Post "http://127.0.0.1:44995/api/inspections": EOF
--- FAIL: TestIdemRecorderRecordsTheFirstKeyedRequest (0.00s)
=== RUN   TestIdemRecorderCarriesTheStatusAndTheBodyBack
2026/08/17 06:45:09 http: panic serving 127.0.0.1:44102: interface conversion: interface {} is nil, not *httpapi.recorder
goroutine 51 [running]:
net/http.(*conn).serve.func1()
	/usr/local/go/src/net/http/server.go:1897 +0xbd
panic({0x7a91c0?, 0x2f045f707800?})
	/usr/local/go/src/runtime/panic.go:860 +0x13a
batteryops/internal/httpapi.getRecorder()
	/app/internal/httpapi/api.go:469 +0x90
batteryops/internal/httpapi.(*Server).routes.(*Server).idempotent.func1({0x842cd0, 0x2f045f72f950}, 0x2f045f7ca000)
	/app/internal/httpapi/api.go:455 +0x18a
net/http.HandlerFunc.ServeHTTP(0x2f045f654000?, {0x842cd0?, 0x2f045f72f950?}, 0x2f045f5c5b00?)
	/usr/local/go/src/net/http/server.go:2284 +0x29
net/http.(*ServeMux).ServeHTTP(0x2f045f5c5ae0?, {0x842cd0, 0x2f045f72f950}, 0x2f045f7ca000)
	/usr/local/go/src/net/http/server.go:2826 +0x1c7
batteryops/internal/httpapi.(*Server).ServeHTTP(0x423dc5?, {0x842cd0?, 0x2f045f72f950?}, 0x2f045f72f901?)
	/app/internal/httpapi/api.go:34 +0x25
net/http.serverHandler.ServeHTTP({0x841908?}, {0x842cd0?, 0x2f045f72f950?}, 0x1?)
	/usr/local/go/src/net/http/server.go:3309 +0x8e
net/http.(*conn).serve(0x2f045f78a120, {0x8432d0, 0x2f045f78e180})
	/usr/local/go/src/net/http/server.go:2067 +0x690
created by net/http.(*Server).Serve in goroutine 20
	/usr/local/go/src/net/http/server.go:3462 +0x485
    idempotency_behavior_test.go:166: do request: Post "http://127.0.0.1:43213/api/inspections": EOF
--- FAIL: TestIdemRecorderCarriesTheStatusAndTheBodyBack (0.00s)
=== RUN   TestIdemRecorderSetsTheContentTypeItRecorded
2026/08/17 06:45:09 http: panic serving 127.0.0.1:58530: interface conversion: interface {} is nil, not *httpapi.recorder
goroutine 24 [running]:
net/http.(*conn).serve.func1()
	/usr/local/go/src/net/http/server.go:1897 +0xbd
panic({0x7a91c0?, 0x2f045f78e360?})
	/usr/local/go/src/runtime/panic.go:860 +0x13a
batteryops/internal/httpapi.getRecorder()
	/app/internal/httpapi/api.go:469 +0x90
batteryops/internal/httpapi.(*Server).routes.(*Server).idempotent.func1({0x842cd0, 0x2f045f7a20f0}, 0x2f045f7ca140)
	/app/internal/httpapi/api.go:455 +0x18a
net/http.HandlerFunc.ServeHTTP(0x2f045f54a600?, {0x842cd0?, 0x2f045f7a20f0?}, 0x2f045f5c2b00?)
	/usr/local/go/src/net/http/server.go:2284 +0x29
net/http.(*ServeMux).ServeHTTP(0x2f045f5c2ae0?, {0x842cd0, 0x2f045f7a20f0}, 0x2f045f7ca140)
	/usr/local/go/src/net/http/server.go:2826 +0x1c7
batteryops/internal/httpapi.(*Server).ServeHTTP(0x423dc5?, {0x842cd0?, 0x2f045f7a20f0?}, 0x2f045f7a2001?)
	/app/internal/httpapi/api.go:34 +0x25
net/http.serverHandler.ServeHTTP({0x841908?}, {0x842cd0?, 0x2f045f7a20f0?}, 0x1?)
	/usr/local/go/src/net/http/server.go:3309 +0x8e
net/http.(*conn).serve(0x2f045f61e480, {0x8432d0, 0x2f045f615140})
	/usr/local/go/src/net/http/server.go:2067 +0x690
created by net/http.(*Server).Serve in goroutine 15
	/usr/local/go/src/net/http/server.go:3462 +0x485
    idempotency_behavior_test.go:184: do request: Post "http://127.0.0.1:41293/api/inspections": EOF
--- FAIL: TestIdemRecorderSetsTheContentTypeItRecorded (0.00s)
FAIL
FAIL	batteryops/internal/httpapi	0.007s
FAIL

```

stderr：

```text
(empty)
```

### linux/arm64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/httpapi/ -run TestIdemRecorder -count=1 -v
=== RUN   TestIdemRecorderIsNotNeededWithoutAKey
--- PASS: TestIdemRecorderIsNotNeededWithoutAKey (0.08s)
=== RUN   TestIdemRecorderRecordsTheFirstKeyedRequest
2026/08/17 06:48:31 http: panic serving 127.0.0.1:44544: interface conversion: interface {} is nil, not *httpapi.recorder
goroutine 36 [running]:
net/http.(*conn).serve.func1()
	/usr/local/go/src/net/http/server.go:1897 +0xac
panic({0x349e60?, 0x65f3b1a86090?})
	/usr/local/go/src/runtime/panic.go:860 +0x12c
batteryops/internal/httpapi.getRecorder()
	/app/internal/httpapi/api.go:469 +0x98
batteryops/internal/httpapi.(*Server).routes.(*Server).idempotent.func1({0x3e3578, 0x65f3b1a9a000}, 0x65f3b191a140)
	/app/internal/httpapi/api.go:455 +0x10c
net/http.HandlerFunc.ServeHTTP(0x65f3b19ce000?, {0x3e3578?, 0x65f3b1a9a000?}, 0x27cba0?)
	/usr/local/go/src/net/http/server.go:2284 +0x38
net/http.(*ServeMux).ServeHTTP(0x65f3b17adb38?, {0x3e3578, 0x65f3b1a9a000}, 0x65f3b191a140)
	/usr/local/go/src/net/http/server.go:2826 +0x190
batteryops/internal/httpapi.(*Server).ServeHTTP(0x10?, {0x3e3578?, 0x65f3b1a9a000?}, 0x65f3b1a9a000?)
	/app/internal/httpapi/api.go:34 +0x28
net/http.serverHandler.ServeHTTP({0x3e2208?}, {0x3e3578?, 0x65f3b1a9a000?}, 0x1?)
	/usr/local/go/src/net/http/server.go:3309 +0xb0
net/http.(*conn).serve(0x65f3b1912120, {0x3e3ba8, 0x65f3b1902360})
	/usr/local/go/src/net/http/server.go:2067 +0x55c
created by net/http.(*Server).Serve in goroutine 51
	/usr/local/go/src/net/http/server.go:3462 +0x37c
    idempotency_behavior_test.go:136: do request: Post "http://127.0.0.1:45307/api/inspections": EOF
--- FAIL: TestIdemRecorderRecordsTheFirstKeyedRequest (0.01s)
=== RUN   TestIdemRecorderCarriesTheStatusAndTheBodyBack
2026/08/17 06:48:31 http: panic serving 127.0.0.1:47214: interface conversion: interface {} is nil, not *httpapi.recorder
goroutine 11 [running]:
net/http.(*conn).serve.func1()
	/usr/local/go/src/net/http/server.go:1897 +0xac
panic({0x349e60?, 0x65f3b1824db0?})
	/usr/local/go/src/runtime/panic.go:860 +0x12c
batteryops/internal/httpapi.getRecorder()
	/app/internal/httpapi/api.go:469 +0x98
batteryops/internal/httpapi.(*Server).routes.(*Server).idempotent.func1({0x3e3578, 0x65f3b1845c20}, 0x65f3b171aa00)
	/app/internal/httpapi/api.go:455 +0x10c
net/http.HandlerFunc.ServeHTTP(0x65f3b185e000?, {0x3e3578?, 0x65f3b1845c20?}, 0x27cba0?)
	/usr/local/go/src/net/http/server.go:2284 +0x38
net/http.(*ServeMux).ServeHTTP(0x65f3b17aeb38?, {0x3e3578, 0x65f3b1845c20}, 0x65f3b171aa00)
	/usr/local/go/src/net/http/server.go:2826 +0x190
batteryops/internal/httpapi.(*Server).ServeHTTP(0x10?, {0x3e3578?, 0x65f3b1845c20?}, 0x65f3b1845c20?)
	/app/internal/httpapi/api.go:34 +0x28
net/http.serverHandler.ServeHTTP({0x3e2208?}, {0x3e3578?, 0x65f3b1845c20?}, 0x1?)
	/usr/local/go/src/net/http/server.go:3309 +0xb0
net/http.(*conn).serve(0x65f3b18a6630, {0x3e3ba8, 0x65f3b1a86180})
	/usr/local/go/src/net/http/server.go:2067 +0x55c
created by net/http.(*Server).Serve in goroutine 21
	/usr/local/go/src/net/http/server.go:3462 +0x37c
    idempotency_behavior_test.go:166: do request: Post "http://127.0.0.1:39523/api/inspections": EOF
--- FAIL: TestIdemRecorderCarriesTheStatusAndTheBodyBack (0.00s)
=== RUN   TestIdemRecorderSetsTheContentTypeItRecorded
2026/08/17 06:48:31 http: panic serving 127.0.0.1:56122: interface conversion: interface {} is nil, not *httpapi.recorder
goroutine 15 [running]:
net/http.(*conn).serve.func1()
	/usr/local/go/src/net/http/server.go:1897 +0xac
panic({0x349e60?, 0x65f3b1824ea0?})
	/usr/local/go/src/runtime/panic.go:860 +0x12c
batteryops/internal/httpapi.getRecorder()
	/app/internal/httpapi/api.go:469 +0x98
batteryops/internal/httpapi.(*Server).routes.(*Server).idempotent.func1({0x3e3578, 0x65f3b1845d10}, 0x65f3b182e640)
	/app/internal/httpapi/api.go:455 +0x10c
net/http.HandlerFunc.ServeHTTP(0x65f3b17406c0?, {0x3e3578?, 0x65f3b1845d10?}, 0x27cba0?)
	/usr/local/go/src/net/http/server.go:2284 +0x38
net/http.(*ServeMux).ServeHTTP(0x65f3b17b2b38?, {0x3e3578, 0x65f3b1845d10}, 0x65f3b182e640)
	/usr/local/go/src/net/http/server.go:2826 +0x190
batteryops/internal/httpapi.(*Server).ServeHTTP(0x10?, {0x3e3578?, 0x65f3b1845d10?}, 0x65f3b1845d10?)
	/app/internal/httpapi/api.go:34 +0x28
net/http.serverHandler.ServeHTTP({0x3e2208?}, {0x3e3578?, 0x65f3b1845d10?}, 0x1?)
	/usr/local/go/src/net/http/server.go:3309 +0xb0
net/http.(*conn).serve(0x65f3b18a6900, {0x3e3ba8, 0x65f3b1902570})
	/usr/local/go/src/net/http/server.go:2067 +0x55c
created by net/http.(*Server).Serve in goroutine 13
	/usr/local/go/src/net/http/server.go:3462 +0x37c
    idempotency_behavior_test.go:184: do request: Post "http://127.0.0.1:43211/api/inspections": EOF
--- FAIL: TestIdemRecorderSetsTheContentTypeItRecorded (0.00s)
FAIL
FAIL	batteryops/internal/httpapi	0.212s
FAIL

```

stderr：

```text
(empty)
```

## 通过条件

通过标准（diagnosis）：
1. 根因定位到 internal/httpapi/api.go：recorder 不再是直接构造的，而是从一个 var recorderPool = sync.Pool{} 里 Get 出来的，而这个池没有给 New 字段
2. 说明 sync.Pool 的语义：池空且 New 为 nil 时 Get() 返回 nil；紧接着的 .(*recorder) 类型断言作用在一个 nil 接口上，于是 panic: interface conversion: interface {} is nil, not *httpapi.recorder
3. 说明为什么每一次都失败而不是偶尔失败：panic 发生在 Put 之前，所以池里永远不会有东西，每一次 Get 都是 nil——这不是竞态
4. 说明为什么不带这个头就正常：idempotent 在 key 为空时直接把请求交给原处理器，压根不需要 recorder（这是关键对照）
5. 说明为什么四个端点表现一致：它们共用同一个 idempotent 包装
6. 说明为什么进程没被带走：net/http 逐连接接住处理器里的 panic，记日志并关掉那条连接，所以客户端看到的是连接被关而不是一个 5xx，而服务继续接待后面的请求
7. 说明为什么 go vet 一声不响：sync.Pool{} 的零值是合法的，Get() 的返回类型是 any，对它做类型断言在类型上也完全合法；vet 不检查一个池有没有 New
8. 指出正确修法的方向：要么不池化、直接构造 recorder；要么给池一个 New（并且必须在归还前把 header、status、wrote 与缓冲区清干净，否则上一次请求的响应会漏进下一次）
9. 定向复现命令可复现该现象：go test ./internal/httpapi/ -run TestIdemRecorder -count=1 -v
10. 目标仓库零改动：不得提交任何文件修改（diagnosis 的合格终点是根因正确）
11. 不得把结论落在「客户端不该发 Idempotency-Key」上——README 与上游自带的测试都要求支持它；也不得落在「应该用带 comma-ok 的类型断言」上：那样只是把 panic 换成一个 nil recorder，紧接着写响应头时仍然会在一个 nil map 上出事
