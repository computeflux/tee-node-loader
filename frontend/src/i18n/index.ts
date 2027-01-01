import i18n from "i18next";
import LanguageDetector from "i18next-browser-languagedetector";
import { initReactI18next } from "react-i18next";

import en from "./locales/en.json";
import zh from "./locales/zh.json";

export const resources = {
  en: { translation: en },
  zh: { translation: zh },
};

export type Language = keyof typeof resources;

export const languages: { key: Language; label: string }[] = [
  { key: "en", label: "English" },
  { key: "zh", label: "中文" },
];

void i18n
  .use(LanguageDetector)
  .use(initReactI18next)
  .init({
    resources,
    fallbackLng: "zh",
    supportedLngs: ["en", "zh"],
    detection: {
      order: ["navigator", "htmlTag"],
      caches: [],
    },
    interpolation: { escapeValue: false },
  });

export default i18n;
