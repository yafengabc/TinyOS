commit: 46e3336
change: 77e9348 鍦ㄨ繘鍏?fault-idle trampoline 鍓嶅叧鎺?MPU锛涜繖娆¤璋冨害鍣ㄧ殑 protection 缂撳瓨锛坄cpu_t.prot_valid`锛夊悓鏃跺け鏁堬紝閬垮厤鈥滀笅涓€浠诲姟鐨勭獥鍙ｆ伆濂界瓑浜庣紦瀛樷€濇椂璺宠繃 `plat_task_protect()`銆佸湪 MPU 鍏抽棴涓嬭窇鐢ㄦ埛鐮併€?baseline: 12e7bc7锛坄77e9348` 宸插叧 MPU锛屼絾 `prot_valid` 浠嶄负 1锛?target/config: QEMU rv32 / rv32smp / arm锛岄粯璁ら厤缃紱`tos build all` 18 鐩爣
board/port/image: 鏈満鏃?RP 鏉裤€侻33 琛?`NOT RUN`锛堣璺緞鍙湪鈥渇ault 鍚庢棤鍙繍琛屼换鍔♀€濇椂杩涘叆锛孮EMU 鍗曟牳璧颁笉鍒帮級銆?toolchain: go 1.27.3 windows/amd64, clang 23.1.4, qemu 11.1.3, python 3.14.9
host: Windows 11, PowerShell

T0: `go build ./...` PASS锛沗go vet ./...` PASS锛沗go test ./... -count=1` PASS銆?T1: `go run ./cmd/tos build all` -> PASS锛?8/18 targets built銆?T2: smoke锛坄ps, prot stack, crash, echo after`锛塧rm PASS銆乺v32 PASS銆乺v32smp PASS銆?T3/T4: `NOT RUN`锛堟棤鏉匡紱瑙佷笅锛夈€?
review finding锛堜负浠€涔堥渶瑕佽繖涓€鎵嬶級锛?- `77e9348` 淇殑鏄湡闂锛歩dle 甯х殑 512 B 鏍堝湪 .bss锛屾浠诲姟鐨?PMSAv8 鏄犲皠涓嶈鐩栧畠锛?  unstack 璧?MUNSTKERR銆傚叧 MPU 鍚?unstack 姝ｅ父锛宍prot null` 100/100銆乻oak 閫氳繃銆?- 浣?`apply_protection()` 鏄寜鈥滅獥鍙?brk/鏍堟槸鍚︿笌缂撳瓨鐩稿悓鈥濆喅瀹氳涓嶈閲嶇紪绋嬬殑
  锛坄kernel/process.c`锛夛紱鍏?MPU 鍙竻浜?`mpu_on`锛屾病娓?`prot_valid`銆備簬鏄€滀笅涓€浠诲姟
  涓庣紦瀛樺畬鍏ㄧ浉鍚屸€濇椂浼氳烦杩?`plat_task_protect()`锛孧PU 淇濇寔鍏抽棴銆傛渶鐜板疄鐨勮Е鍙戞槸鍚屼竴
  杩涚▼鐨勫厔寮熺嚎绋嬪叡鐢ㄧ粍鏍堬紙绐楀彛銆乥rk銆佹爤鍏ㄧ浉鍚岋級锛涚幇鏈夋祴璇曟瘡娆℃柊杩涚▼绐楀彛閮戒笉鍚岋紝
  鎵€浠?accept33 鏄豢鐨勶紝浣嗕笉鍙樺紡涓嶈兘闈犺繖涓€?- 淇硶锛氭柊澧?`process_prot_invalidate()`锛堝彧娓呭綋鍓?CPU 鐨?`prot_valid`锛夛紝鍦ㄧ鍙?  缁曡繃 `apply_protection()` 鏀圭‖浠剁殑鍦版柟璋冪敤銆備笅涓€娆″垏鎹㈠嵆浣垮懡涓紦瀛樹篃浼氶噸缂栫▼锛?  `mpu_on` 宸叉竻锛宍plat_task_protect()` 浼氶噸鏂版墦寮€ MPU銆?
鏉夸晶寰呰ˉ锛堝苟鍏?#106 鍓╀綑鐨?Pico 2 琛岋級锛?- 涓ゆ灇 ARM 闀滃儚锛歚prot null` 寰幆 100 娆?+ D 缁勪簲渚嬶紙蹇呴』浠嶇劧 `MemManage`锛岃鏄?  MPU 宸查噸鏂版墦寮€锛夛紱鍐嶅姞涓€娆?10 鍒嗛挓 soak銆?- RP2040 / RV32 / C3 涓嶈蛋杩欐潯璺緞锛堟棤 MPU / 涓嶇敤 trampoline锛夛紝涓嶉渶瑕侀噸璺戙€?
