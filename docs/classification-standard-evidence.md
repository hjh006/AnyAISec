# 分类分级标准库 · 八项资料核验记录

截至 2026-12-14，在[标准库](classification-standards.md)中可按编号、名称或字段查阅这 8 项的 852 个数据项和 504 条判断分支。已核验 1 份正式全文、2 份完整报批稿、1 份正式文本的部分章节。其余 4 项查到主管部门或标准平台的公开说明，另将关联文件的可用内容按来源分列。**仍有 7 项缺少完整正式文本，不能据此声称已提取正式版的全部规则。**

数据项是按版本、分类路径和名称区分的查阅条目。数量包含平台编写的实际字段、对照和例外。每项都能查看如何识别、与什么区分、如何评估和该看哪些材料。判断分支还包括证据不足和转人工复核的结果。

| 文件 | 取得的材料 | 数据项 | 判断分支 | 推荐检索词 |
|---|---|---:|---:|---|
| SL/T 864—2026 水利数据分类分级规则 | 正式全文 | 200 | 96 | 灌区、数字正射影像图 |
| SJ/T 12043—2025 工业数据分类分级指南 | 完整报批稿 | 173 | 57 | 工况状态、物流数据 |
| YD/T 6617—2025 车联网平台重要数据识别指南 | 完整报批稿 | 93 | 56 | 车外真实号牌图像、训练影像及消息集 |
| GA/T 2369—2026 公安视频图像信息数据分类分级指南 | 正式文本试读 | 67 | 36 | 原始视频、视频片段编号 |
| 自然资办发〔2025〕11 号 地理信息数据分类分级工作指南（试行） | 主管部门说明与关联国标征求意见稿 | 84 | 75 | 正射校正影像 |
| YD/T 3802—2025 电信领域数据安全分级保护要求 | 官方适用范围、关联规定和国标征求意见稿 | 90 | 97 | 通话时长、服务器机架数、年度活跃用户数 |
| YD/T 7344—2026 工业互联网数据安全分类分级要求 | 官方适用范围、关联规定和国标征求意见稿 | 96 | 64 | 设计图纸、租户标识 |
| YD/T 7441—2026 互联网域名服务数据分类分级方法 | 公开范围、域名管理相关文件和国标征求意见稿 | 49 | 23 | 域名、注册联系人、主域名服务器名称 |

## 1. 水利

按编号在[水利部水利技术标准查询系统](http://gjkj.mwr.gov.cn/jsjd1/bzcx/)进入「在线阅览」，核对正文和附录。另见[水利标准公开说明](https://www.sac.gov.cn/xw/bzhdt/art/2020/art_fa412e3743764b25b05ac02190f46846.html)、[出版社章节与版本](https://www.shuizhishi.cn/knowledge/v/bookInfo/20/7828297.html)及[发布信息](https://slt.hunan.gov.cn/slt/xxgk/slxw/slxw_1/202601/t20260119_33897364.html)。

- 第 1、3—8 章归纳为 7 条可选规则，含非涉密适用范围、主类确定、影响矩阵与级别特征、分级要素、汇聚与衍生、编目审核。1—3 级对应一般数据，4 级对应重要数据，5 级对应核心数据。
- 附录 A 的最低参考条件按对象拆分。灌区作为工程实体与作为其他管理对象分别对照 2 级和 3 级。空间数据按产品、范围与精度组合核对。标明涉密的情形停止套用非涉密分支。附录 B 的识别因素、附录 C 和 D 的清单与审核内容分别归入判断和核验步骤。
- 第 6.2 条表 3 将公共利益遭受严重危害对应到 4 级，表 2 的 5 级特征也涉及严重危及公共利益。页面同时保留两处信息，标注「4 级待复核」，交由经办人结合实际场景与主管意见确认。

## 2. 工业

[全国标准信息公共服务平台正式题录](https://std.samr.gov.cn/hb/search/stdHBDetailed?id=53F41DDFDC493089E06397BE0A0A51F6)和[起草单位发布说明](https://www.cics-cert.org.cn/web_root/webpage/articlecontent_101002_1986331388650983425.html)用于核版本及适用范围。核到的 28 页资料封面为报批稿，标准号和日期仍为占位内容。[行业标准备案入口](https://hbba.sacinfo.org.cn/portal/online/6e91bb90881c27ff528ed6809e1c3dbd0348b72e1303eddbbf9be8df638c37e0)未提供可核对的正式全文。

按报批稿第 5—11 章和附录 A、B 整理。先分工业企业和平台企业，再按实际处理环节归域，复核同名数据的不同用途。覆盖表 B.1—B.4 中钢铁、石油、电子、烟草 131 个行业示例，另列通用字段与平台实务。影响矩阵中的一般数据三级不能换算为重要数据。重要和核心仍须按适用文件分别确认。[工信部试行指南](https://www.miit.gov.cn/jgsj/xxjsfzs/wjfb/art/2020/art_4a24ace1dd824fe8b4b449c4aad9338a.html)仅用于业务维度对照。

## 3. 车联网

对照[正式题录](https://std.samr.gov.cn/hb/search/stdHBDetailed?id=490534C38E2AC1A3E06397BE0A0A0AB9)、[行业报批公示第 2 项](https://miit.ccsa.org.cn/pclistDetail?id=83)和[中国通信标准化协会公开报批稿](https://ccsaweb.eos-beijing-7.cmecloud.cn/ccsa/20250807/6d2d340f2eb14173a582ed49157fec8f/6d2d340f2eb14173a582ed49157fec8f.pdf)。公开稿封面仍为占位编号。[备案入口](https://hbba.sacinfo.org.cn/portal/online/649b008fc2986f3fe85311391b26207361179f54b87450a826f58e9482824cbb)尚缺可供逐条比对的正式版。

按第 1、3、5—8 章和附录 A、B 整理车辆、网络、驾驶自动化、服务、个人信息及衍生数据。区分可识别人数、车辆数、真实目标框较短一边、图片或影像数量、里程及累计时长。单列服务规模与在线升级的组合关系，严格区分「达到」和「超过」。整幅图像尺寸不能替代真实目标框尺寸。任何报批稿门槛都不能用于排除[汽车数据安全管理若干规定（试行）第三条](https://www.cac.gov.cn/2021-08/20/c_1631049984897667.htm)的独立条件。

## 4. 公安视频图像

核对[公安部发布记录](https://ywtb.mps.gov.cn/gabzh/portal/stdDetail/320329)、[国家数字标准馆题录](https://ndls.cnis.ac.cn/standard/detail/09c39c25a3da570bd245a1b558226e88)和[正文试读](https://www.renrendoc.com/paper/530750631.html)。按封面及题录标记版本，核对目录和第 1—4 章可见部分。区分原件与元数据、整理结果、传输记录、共享交付和其他系统保存的副本。

第 5—7 章及附录 A、B 未能完整核对，未填入推测的分类码、等级码或执行细则。[GB/T 44297—2024](https://openstd.samr.gov.cn/bzgk/std/newGbInfo?hcno=327D79BC610485DA2CCFB702E91D6716)的对象和[国务院令第 799 号](https://www.mee.gov.cn/zcwj/gwywj/202502/t20250211_1102044.shtml)的适用要求分别标记，不能代替 GA/T 2369 的代码表。

## 5. 地理信息

[主管部门说明](https://ghzyj.sh.gov.cn/hyxw/20250521/3eab32ad4ad94c299c03bbeea72fbcf8.html)明确基础地理信息、遥感影像、专题地理信息三大类与工作步骤。[深圳市政府文件解读](https://www.sz.gov.cn/szzt2010/wgkzl/jcgk/jchgk/content/mpost_12899687.html)可核文号。与主管部门分类不一致的网络转载未作为依据。

尚缺该文号对应的完整附件。细目、连续面积、精度和例外来自[《重要数据识别目录 地理信息》征求意见稿及编制说明](https://std.samr.gov.cn/gb/search/gbDetailed?id=529F2913D08FD74EE06397BE0A0A81F3)。页面以草案标识展示，不能作为试行指南的正式阈值。

## 6. 电信

按[正式题录](https://std.samr.gov.cn/hb/search/stdHBDetailed?id=490534C38E29C1A3E06397BE0A0A0AB9)和[行业公示第 1 项](https://miit.ccsa.org.cn/pclistDetail?id=83)确认范围。[备案入口](https://hbba.sacinfo.org.cn/portal/online/649b008fc2986f3fe85311391b262073993f1e524c90e223b470881f5e43886b)未取得 2025 版正式分级保护控制表，不沿用旧版措施。

按[工信部数据安全管理办法](https://www.miit.gov.cn/gyhxxhb/jgsj/wlaqglj/sjaq/art/2022/art_8aefad495b3940f8a3236eef1d83096c.html)和[电信国标征求意见稿及编制说明](https://std.samr.gov.cn/gb/search/gbDetailed?id=529F2913D08BD74EE06397BE0A0A81F3)分别拆解用户身份、业务使用记录、通信内容、统计和设施关联。话单中的时间与时长不能直接按通信内容处理。草案数量条件不绑定行业标准等级。

## 7. 工业互联网

按[正式题录](https://std.samr.gov.cn/hb/search/stdHBDetailed?id=60607FBFA6BC1E09E06397BE0A0ACF94)与[行业公示第 40 项](https://miit.ccsa.org.cn/pclistDetail?id=97)核版本。标准于 2026-12-01 实施，选标状态仍按 2026-11-11 快照显示。未获得正式分类和分级明细表。

依据[工业互联网标识管理办法](https://gxca.miit.gov.cn/zwgk/zcwj/wjfb/art/2020/art_19f59a181a4948f6861997a6e94d61de.html)区分注册、解析、维护、变更和备份。另据[工业国标征求意见稿及编制说明](https://std.samr.gov.cn/gb/search/gbDetailed?id=529F2913D088D74EE06397BE0A0A81F3)对照业务领域、主体与行业条件。[企业网络安全分类分级](https://www.miit.gov.cn/jgsj/waj/wjfb/art/2025/art_72d3dab251474245908611263f50b096.html)和一份数据的安全等级分别核对。

## 8. 域名服务

[正式题录](https://std.samr.gov.cn/hb/search/stdHBDetailed?id=5A166B0E8C362BDAE06397BE0A0A0423)与[行业公示第 99 项](https://miit.ccsa.org.cn/pclistDetail?id=98)把涉密、核心和重要数据列为排除项。协会详情摘要仅列涉密。平台按前两处公开范围先分流，属性未明时保留待核。[备案入口](https://hbba.sacinfo.org.cn/portal/online/0ebd642940e044d4805d8210ad97e6d0f6b5f90d5a4e0fe2fc358740e19b9191)尚未获得正式示例表。

[互联网域名管理办法](https://sdca.miit.gov.cn/zwgk/fgbz/art/2025/art_36af27bf240c43b69e4c4c17491e26bd.html)及[国家顶级域名注册实施细则](https://www.cnnic.cn/n4/2022/0817/c93-335.html)支持注册与转移业务的主体和材料辨别。普通解析记录、查询日志与重点设施资料按不同对象核查。关联的[电信国标征求意见稿](https://std.samr.gov.cn/gb/search/gbDetailed?id=529F2913D08BD74EE06397BE0A0A81F3)仅用于补充对照。

## 获得新版本后的复核

1. 核对发布机构、正式编号、日期、勘误与替代关系。比对正文和附录中的对象、单位、比较符号、组合逻辑、适用范围与例外。
2. 将有同版正式依据的条款登记到目录。保留版本间差异、资料性示例和平台实务的来源标识。关联国标或其他法规不能直接改署成该版本的正式条款。
3. 更新数据项和判定分支的引用，验证边界、适用范围、选标权限、旧版快照和参考资料隔离，复核目录日期后再开放相应选择。
