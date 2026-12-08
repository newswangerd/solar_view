<script setup lang="ts">
import { computed, onMounted, reactive, watch } from "vue";

type Schema = Record<string, any>;

const props = defineProps<{
  schema: Schema;
  modelValue: Record<string, any>;
  path?: string;
  errors?: Record<string, string>;
  disabled?: boolean;
}>();

const emit = defineEmits<{ (e: "update:modelValue", v: Record<string, any>): void }>();
const jsonErrors = reactive<Record<string, string>>({});

const obj = computed(() => props.modelValue ?? {});
const properties = computed<Record<string, Schema>>(() => props.schema?.properties ?? {});
const required = computed<string[]>(() => props.schema?.required ?? []);
const ownError = computed(() => (props.path ? (props.errors?.[props.path] ?? "") : ""));

function clone(v: any): any {
  return v === undefined ? v : JSON.parse(JSON.stringify(v));
}

function ensureDefaults() {
  const target = props.modelValue;
  if (!target) return;
  for (const [name, prop] of Object.entries(properties.value)) {
    if (!(name in target) || target[name] === null || target[name] === undefined) {
      if ("default" in prop) {
        target[name] = clone(prop.default);
      } else if (prop.type === "object" && prop.properties) {
        target[name] = {};
      }
    }
  }
}

onMounted(ensureDefaults);
watch(properties, ensureDefaults);

function childPath(name: string): string {
  return props.path ? `${props.path}/${name}` : `/${name}`;
}

function fieldError(name: string): string {
  const key = childPath(name);
  return props.errors?.[key] ?? "";
}

function isRequired(name: string): boolean {
  return required.value.includes(name);
}

function inputType(prop: Schema): string {
  if (prop["x-secret"]) return "password";
  if (prop.format === "uri" || prop.format === "url") return "url";
  if (prop.format === "email") return "email";
  return "text";
}

function secretPlaceholder(prop: Schema): string {
  return prop["x-secret"] ? "•••• (unchanged)" : "";
}

function nested(name: string): Record<string, any> {
  if (!obj.value[name] || typeof obj.value[name] !== "object") obj.value[name] = {};
  return obj.value[name];
}

function arrayOfPrimitive(prop: Schema): boolean {
  const t = prop.items?.type;
  return Array.isArray(prop.items) === false && (t === "string" || t === "number" || t === "integer");
}

function defaultItem(prop: Schema): any {
  if (prop.items?.default !== undefined) return clone(prop.items.default);
  return prop.items?.type === "number" || prop.items?.type === "integer" ? 0 : "";
}

function addItem(name: string, prop: Schema) {
  if (!Array.isArray(obj.value[name])) obj.value[name] = [];
  obj.value[name].push(defaultItem(prop));
}

function removeItem(name: string, index: number) {
  obj.value[name]?.splice(index, 1);
}

function jsonText(value: any): string {
  try {
    return JSON.stringify(value ?? null, null, 2);
  } catch {
    return "null";
  }
}

function setJSON(name: string, event: Event) {
  const text = (event.target as HTMLTextAreaElement).value;
  try {
    obj.value[name] = JSON.parse(text);
    delete jsonErrors[name];
  } catch {
    jsonErrors[name] = "Invalid JSON";
  }
}

function hasNestedSchema(prop: Schema): boolean {
  return prop.type === "object" && prop.properties && Object.keys(prop.properties).length > 0;
}

function updateNested(name: string, value: Record<string, any>) {
  obj.value[name] = value;
  emit("update:modelValue", obj.value);
}
</script>

<template>
  <div class="schema-form">
    <p v-if="errors?.['']" class="error">{{ errors[""] }}</p>
    <p v-if="ownError" class="error">{{ ownError }}</p>
    <div v-for="(prop, name) in properties" :key="name" class="field">
      <label :for="`f-${childPath(name)}`">
        {{ prop.title ?? name }}<span v-if="isRequired(name)"> *</span>
      </label>

      <template v-if="prop.enum">
        <select
          :id="`f-${childPath(name)}`"
          v-model="obj[name]"
          :disabled="disabled"
        >
          <option v-for="option in prop.enum" :key="String(option)" :value="option">
            {{ option }}
          </option>
        </select>
      </template>

      <template v-else-if="prop.type === 'string'">
        <input
          :id="`f-${childPath(name)}`"
          v-model="obj[name]"
          :type="inputType(prop)"
          :placeholder="secretPlaceholder(prop)"
          :disabled="disabled"
        />
      </template>

      <template v-else-if="prop.type === 'number' || prop.type === 'integer'">
        <input
          :id="`f-${childPath(name)}`"
          v-model.number="obj[name]"
          type="number"
          :min="prop.minimum"
          :max="prop.maximum"
          :step="prop.type === 'integer' ? 1 : prop.multipleOf ?? 'any'"
          :disabled="disabled"
        />
      </template>

      <template v-else-if="prop.type === 'boolean'">
        <label class="row small">
          <input v-model="obj[name]" type="checkbox" :disabled="disabled" />
          <span>{{ prop.description ?? "Enabled" }}</span>
        </label>
      </template>

      <template v-else-if="hasNestedSchema(prop)">
        <fieldset class="card" style="margin: 0.3rem 0 0; padding: 0.7rem">
          <SchemaForm
            :schema="prop"
            :model-value="nested(name)"
            :path="childPath(name)"
            :errors="errors"
            :disabled="disabled"
            @update:model-value="(v: Record<string, any>) => updateNested(name, v)"
          />
        </fieldset>
      </template>

      <template v-else-if="prop.type === 'array' && arrayOfPrimitive(prop)">
        <div v-if="Array.isArray(obj[name])">
          <div v-for="(_, index) in obj[name]" :key="index" class="hours-row">
            <input
              v-model="obj[name][index]"
              :type="prop.items.type === 'string' ? 'text' : 'number'"
              :disabled="disabled"
            />
            <button type="button" class="small danger" :disabled="disabled" @click="removeItem(name, index)">
              Remove
            </button>
          </div>
        </div>
        <button type="button" class="small" :disabled="disabled" @click="addItem(name, prop)">Add</button>
      </template>

      <template v-else>
        <textarea
          :value="jsonText(obj[name])"
          class="mono"
          :disabled="disabled"
          @change="setJSON(name, $event)"
        ></textarea>
        <span v-if="jsonErrors[name]" class="error">{{ jsonErrors[name] }}</span>
      </template>

      <span v-if="prop.description && prop.type !== 'boolean'" class="help">{{ prop.description }}</span>
      <span v-if="fieldError(name)" class="error">{{ fieldError(name) }}</span>
    </div>
  </div>
</template>
