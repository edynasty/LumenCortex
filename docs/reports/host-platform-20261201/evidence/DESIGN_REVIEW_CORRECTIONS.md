# 设计一致性复核记录

范围：本轮设计文档。一次独立子任务只读检查，不是Core代码终审，不改变历史Finding台账。以下问题在最终设计包内修正；没有因此修改生产代码或重跑Core套件。

| ID | 设计问题 | 已采用修正 | 后续门禁 |
|---|---|---|---|
| DREV-01 | opaque revision却要求客户端比较新旧 | revision只作相等性/CAS；每资源单flight+dirty重读，旧connection/view generation响应丢弃 | HP-G08 |
| DREV-02 | 允许外部Engine写同Store，但只监听本Engine bus | 活跃订阅预算化周期权威再核验；不可仅查水位；外部owner内存状态诚实unknown | HP-G07/08 |
| DREV-03 | 可取消drain与原不可撤回Shutdown混同 | Quiescing只封新顶层准入，允许已有Run的合法后续工作；Stopping才调用原Shutdown且不可回Ready | HP-G17 |
| DREV-04 | receipt一个phase字段混合未知结果和处置完成 | phase/outcome/dispositionRef分开；原outcome_unknown不被核验结果覆盖 | HP-G11/23 |
| DREV-05 | 无应用ACK却声称精确统计所有未交付网络字节 | 限应用队列/写入/连接/允许缓冲；Write成功不是收到；cursor由client解析后保存 | HP-G16/22 |

主设计进一步明确两点：幂等payload GC保留tombstone并撤销旧namespace准入；plugins.json当前没有跨Engine CAS，新增单writer协调是后续实现，旧不合作writer只能检测外部变更，不能声称原子一致。

这些修正是设计推导与当前源码约束的一致性结果。实现阶段仍需实际门禁证明，文档一致性不能代替运行时正确性。

