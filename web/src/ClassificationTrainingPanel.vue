<script setup lang="ts">
import ModelRegistry from './ModelRegistry.vue'
import LocalProjection from './LocalProjection.vue'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, assetCategoryLabels, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import type { ClassificationRecord } from './classification-standards'
import CapabilityAssetPicker from './CapabilityAssetPicker.vue'
interface Model {id:number;name:string;algorithm:string;datasetDigest:string;modelDigest:string;createdAt:string;createdBy:number;trainCount:number;minScore:number;evaluation:{count:number;accuracy:number;macroF1:number;perClass:unknown;confusion:unknown}}
interface Prediction {id:number;modelId:number;assetId:number;assetRevision:number;category:string;scores:{category:string;relativeScore:number}[];matchedTokens:string[];reason:string;createdAt:string}
const props=defineProps<{workspace:Workspace}>();const emit=defineEmits<{sessionExpired:[]}>();const base=workspacePath(props.workspace.slug)+'/classification/training/models',editor=computed(()=>['owner','operator'].includes(props.workspace.role))
const models=ref<Model[]>([]),modelId=ref(''),asset=ref<ClassificationRecord>(),prediction=ref<Prediction|null>(null),predicting=ref(false),error=ref(''),notice=ref('');const busy=computed(()=>predicting.value);const selected=computed(()=>models.value.find(m=>String(m.id)===modelId.value));const active=new AbortController();let sequence=0
function failed(e:unknown){if(active.signal.aborted)return;if(e instanceof ApiError&&e.status===401)emit('sessionExpired');else error.value=e instanceof Error&&!(e instanceof ApiError)&&!(e instanceof TypeError)?e.message:describeError(e)}
async function load(){try{const r=await request<{items:Model[]}>(base,{signal:active.signal});models.value=r.items;if(!models.value.some(m=>String(m.id)===modelId.value))modelId.value=models.value[0]?String(models.value[0].id):''}catch(e){failed(e)}}
async function predict(){if(!asset.value||!selected.value||!editor.value||busy.value)return;const seq=++sequence;predicting.value=true;prediction.value=null;error.value='';try{const r=await request<Prediction>(base+'/'+selected.value.id+'/predict',{method:'POST',body:JSON.stringify({assetId:Number(asset.value.asset.id),revision:asset.value.revision}),signal:active.signal});if(seq===sequence)prediction.value=r}catch(e){if(seq===sequence)failed(e)}finally{if(seq===sequence)predicting.value=false}}
watch([asset,modelId],()=>{sequence++;prediction.value=null;predicting.value=false})
const percent=(n:number)=>Number.isFinite(n)?(n*100).toFixed(1)+'%':'未报告'
onMounted(load);onBeforeUnmount(()=>{active.abort()})
</script>
<template>
<section class="training-panel">
  <ModelRegistry :workspace="workspace" @session-expired="emit('sessionExpired')" />
  <h3>历史训练记录与独立统计</h3>
  <p class="table-secondary">旧模型仅供回看与参考预测。下方客户侧统计不能作为版本发布或节点采用的依据。</p>
  <div class="ac-fields">
    <LocalProjection :slug="workspace.slug" kind="classification_training" />
    <LocalProjection :slug="workspace.slug" kind="classification_evaluation" />
  </div>
  <p v-if="error" class="message message-error" role="alert">{{error}}</p>
  <p v-if="notice" class="message message-success" role="status">{{notice}}</p>
<section class="panel training-form"><label>历史模型<select v-model="modelId"><option value="">请选择模型</option><option v-for="m in models" :key="m.id" :value="String(m.id)">{{m.name}} · #{{m.id}}</option></select></label><p v-if="!models.length" class="empty-state">尚无已训练模型。默认规则识别引擎仍可正常使用。</p><template v-if="selected"><dl class="training-metrics"><div class="glass-spotlight"><dt>算法</dt><dd>{{selected.algorithm}}</dd></div><div class="glass-spotlight"><dt>训练样本</dt><dd>{{(selected.trainCount ?? 0).toLocaleString('zh-CN')}}</dd></div><div class="glass-spotlight"><dt>独立评估样本</dt><dd>{{(selected.evaluation?.count ?? 0).toLocaleString('zh-CN')}}</dd></div><div class="glass-spotlight"><dt>评估准确率</dt><dd>{{percent(selected.evaluation?.accuracy ?? NaN)}}</dd></div><div class="glass-spotlight"><dt>宏平均 F1</dt><dd>{{percent(selected.evaluation?.macroF1 ?? NaN)}}</dd></div></dl><p>结果仅反映这份评估集；不代表所有行业、来源或法律分类的整体准确率。</p><details><summary>每类指标、混淆矩阵与版本证据</summary><pre data-copy-enhanced="true">{{JSON.stringify({perClass:selected.evaluation?.perClass,confusion:selected.evaluation?.confusion,datasetDigest:selected.datasetDigest,modelDigest:selected.modelDigest,minScore:selected.minScore,createdAt:selected.createdAt},null,2)}}</pre></details></template></section>
<section class="panel training-form"><h3>对实际资产生成本地参考</h3><CapabilityAssetPicker :workspace="workspace" @change="asset=$event" @session-expired="emit('sessionExpired')"/><p v-if="asset">资产 #{{asset.asset.id}} · {{asset.asset.name}}<template v-if="asset.revision != null"> · 分类修订 v{{asset.revision}}</template></p><button class="button button-primary" :disabled="!selected||!asset||!editor||busy" @click="predict">{{busy?'识别中…':'生成本地模型参考'}}</button><article v-if="prediction" class="training-prediction"><h3>{{assetCategoryLabels[prediction.category]||prediction.category||'未达到采用分数，需人工核对'}}</h3><p>{{prediction.reason}}</p><p>匹配词项：{{prediction.matchedTokens.join('、')||'未匹配到有效词项'}}</p><ul><li v-for="score in prediction.scores" :key="score.category">{{assetCategoryLabels[score.category]||score.category}}：相对分数 {{score.relativeScore.toFixed(3)}}</li></ul><small>模型 #{{prediction.modelId}} · 资产修订 v{{prediction.assetRevision}} · {{formatDate(prediction.createdAt)}}</small><p>相对分数不是校准概率；不自动写入正式分类，也不认定重要或核心数据。</p></article></section></section></template>
<style scoped>
.training-panel { display: grid; gap: 18px; min-width: 0; }
.training-panel > .panel-heading { padding: 0; }
.training-panel h2 { font-size: 18px; letter-spacing: -0.02em; }
.training-panel h3 { font-size: 15px; letter-spacing: -0.015em; }
.training-panel p:not(.message):not(.empty-state), .training-panel li { font-size: var(--type-caption); line-height: 1.8; color: var(--secondary); max-width: 72ch; }
.training-form > .empty-state { margin: 2px 0 0; }
.training-form { display: grid; gap: 15px; padding: 20px 22px; }
.training-form-row { display: grid; grid-template-columns: minmax(0, 1.6fr) minmax(160px, 0.7fr); gap: 14px; align-items: end; }
.training-form label { display: grid; gap: 7px; font-size: var(--type-meta); font-weight: 600; }
.training-form input, .training-form select, .training-form textarea { min-width: 0; max-width: 100%; }
.training-form > .button { justify-self: start; }
.training-metrics { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); gap: 12px; margin: 0; }
.training-metrics > div {
  padding: 14px 16px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  box-shadow: var(--card-specular);
  background:
    linear-gradient(90deg, var(--accent), transparent) top 0 left 14px / calc(100% - 28px) 2px no-repeat,
    var(--surface-solid);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.training-metrics > div:nth-child(4),
.training-metrics > div:nth-child(5) {
  background:
    linear-gradient(90deg, var(--teal), transparent) top 0 left 14px / calc(100% - 28px) 2px no-repeat,
    var(--surface-solid);
}
.training-metrics > div:hover { transform: translateY(-1px); border-color: var(--spot-border); box-shadow: var(--card-specular), var(--card-shadow); }
.training-metrics dt { font-size: var(--type-caption); color: var(--secondary); font-weight: 560; }
.training-metrics dd { margin: 7px 0 0; font-size: 18px; font-weight: 700; letter-spacing: -0.02em; font-variant-numeric: tabular-nums; overflow-wrap: anywhere; color: var(--ink); }
.training-prediction {
  padding: 16px 18px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  box-shadow: var(--card-specular);
  background:
    linear-gradient(90deg, var(--violet), var(--accent), var(--teal)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 72%, var(--surface-solid));
  display: grid;
  gap: 8px;
}
.training-prediction li { font-variant-numeric: tabular-nums; }
.training-panel details {
  font-size: var(--type-caption);
  padding: 12px 16px;
  border: 1px solid var(--card-border);
  border-radius: 12px;
  background: color-mix(in srgb, var(--surface-subtle) 50%, var(--surface-solid));
  box-shadow: var(--card-specular);
}
.training-panel details[open] > summary { padding-bottom: 10px; margin-bottom: 10px; border-bottom: 1px solid var(--line); }
.training-panel summary { cursor: pointer; color: var(--accent); min-height: 28px; font-weight: 600; transition: color 160ms var(--ease-apple); }
.training-panel summary:hover { color: var(--ink); }
.training-panel pre { white-space: pre-wrap; overflow-wrap: anywhere; max-height: 360px; overflow: auto; }
.training-panel small { font-size: var(--type-caption); color: var(--secondary); }
.actions { display: flex; flex-wrap: wrap; gap: 10px; justify-content: flex-end; }
@media (max-width: 900px) { .training-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 640px) { .training-form-row { grid-template-columns: minmax(0, 1fr); } }
</style>
