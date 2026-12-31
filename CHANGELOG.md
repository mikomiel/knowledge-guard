# Changelog

## 0.1.0 (2026-12-31)


### Features

* add an agent skill for the MCP tools ([#76](https://github.com/mikomiel/knowledge-guard/issues/76)) ([3ae8b66](https://github.com/mikomiel/knowledge-guard/commit/3ae8b66732ea668bdc386f226f8ac6fc0125b5d8))
* add the command doctor ([#75](https://github.com/mikomiel/knowledge-guard/issues/75)) ([8962a32](https://github.com/mikomiel/knowledge-guard/commit/8962a32eaf200461e64af7d81334090c15fd836f))
* add the commands index, search and mcp ([#53](https://github.com/mikomiel/knowledge-guard/issues/53)) ([f0b90c7](https://github.com/mikomiel/knowledge-guard/commit/f0b90c79ecd782910476cc03c60009c86e5c2e7f))
* add the tools list_collections and index_status ([#70](https://github.com/mikomiel/knowledge-guard/issues/70)) ([8e21ff8](https://github.com/mikomiel/knowledge-guard/commit/8e21ff813f65d00fb98ba89a94480de9f422ff8a))
* **cli:** check sources and changes in doctor ([#77](https://github.com/mikomiel/knowledge-guard/issues/77)) ([15cd19a](https://github.com/mikomiel/knowledge-guard/commit/15cd19a60cf02bce6c26200802800a9cde43ea72)), refs [#15](https://github.com/mikomiel/knowledge-guard/issues/15)
* **config:** add profiles for front matter and file patterns ([#56](https://github.com/mikomiel/knowledge-guard/issues/56)) ([4d0b200](https://github.com/mikomiel/knowledge-guard/commit/4d0b20086203cae660477ecdeac5eb4d2966747e))
* **config:** set a policy for each source ([#59](https://github.com/mikomiel/knowledge-guard/issues/59)) ([b42fce7](https://github.com/mikomiel/knowledge-guard/commit/b42fce77213b82d5001f0caa0cf3d70807bf0bb5))
* **doc:** cut the comments of Obsidian notes ([#73](https://github.com/mikomiel/knowledge-guard/issues/73)) ([f244646](https://github.com/mikomiel/knowledge-guard/commit/f244646100b6005cc0da522c859e71ca31c6805a))
* **doc:** read front matter and sections of Markdown ([#47](https://github.com/mikomiel/knowledge-guard/issues/47)) ([1513210](https://github.com/mikomiel/knowledge-guard/commit/15132103b6125ebf060227bd77736401e68955c8))
* **index:** block a large change of the number of documents ([#69](https://github.com/mikomiel/knowledge-guard/issues/69)) ([a6ac077](https://github.com/mikomiel/knowledge-guard/commit/a6ac077e4c11b41a6113dcff769afd86adef33a3))
* **index:** report each source and its uncommitted changes ([#67](https://github.com/mikomiel/knowledge-guard/issues/67)) ([ca4484a](https://github.com/mikomiel/knowledge-guard/commit/ca4484a1a313459df2fa685f5ddec6f042286668))
* **policy:** add the fail-closed visibility policy ([#46](https://github.com/mikomiel/knowledge-guard/issues/46)) ([9ab1f8e](https://github.com/mikomiel/knowledge-guard/commit/9ab1f8e9a7808ad106b7de3352f3a5de5ebb1e33))
* read an Obsidian vault without its comments ([#74](https://github.com/mikomiel/knowledge-guard/issues/74)) ([3fe747f](https://github.com/mikomiel/knowledge-guard/commit/3fe747f68650eb4227c29e9f7c2f1a3146328595))
* **read:** add the command get and the tool get_document ([#58](https://github.com/mikomiel/knowledge-guard/issues/58)) ([c697ffc](https://github.com/mikomiel/knowledge-guard/commit/c697ffc25293d3a284433036301551cba5eaf57f))
* **read:** open a wikilink ([#71](https://github.com/mikomiel/knowledge-guard/issues/71)) ([41c7fb6](https://github.com/mikomiel/knowledge-guard/commit/41c7fb6188b36c9e9f7aab36df931fd204d03508))
* **search:** add the index and the search over it ([#51](https://github.com/mikomiel/knowledge-guard/issues/51)) ([a2b9063](https://github.com/mikomiel/knowledge-guard/commit/a2b9063f14de33773266d4f8dbb9d843d1ec64bc))
* **search:** give at most five results without scores ([#65](https://github.com/mikomiel/knowledge-guard/issues/65)) ([6219379](https://github.com/mikomiel/knowledge-guard/commit/62193790142d98b74f8081bd9fdc1bac36a710c0))
* **server:** serve MCP over HTTP with a token ([#57](https://github.com/mikomiel/knowledge-guard/issues/57)) ([683daa3](https://github.com/mikomiel/knowledge-guard/commit/683daa3109546a4ede244a3bdd732a4eb6a97654))
* **source:** read the configuration and the documents ([#52](https://github.com/mikomiel/knowledge-guard/issues/52)) ([dadcd2a](https://github.com/mikomiel/knowledge-guard/commit/dadcd2ab7ff560f53be01e82e0d2fa35316093fc))
* **words:** match Polish and English word forms ([#48](https://github.com/mikomiel/knowledge-guard/issues/48)) ([70dcd01](https://github.com/mikomiel/knowledge-guard/commit/70dcd01e86ec58678a925afa43e6faa64e434a78))


### Bug Fixes

* **cli:** quote the path in a suggested command for the shell ([#78](https://github.com/mikomiel/knowledge-guard/issues/78)) ([07ad64a](https://github.com/mikomiel/knowledge-guard/commit/07ad64adb3b2457c4d9de60ccc3bb0f35357f6e7))
* **search:** match -oes plurals, codes and questions in two languages ([#60](https://github.com/mikomiel/knowledge-guard/issues/60)) ([be42cad](https://github.com/mikomiel/knowledge-guard/commit/be42cad6aad8f6cee09db1bff0c3bc8cab122928))


### Performance Improvements

* **index:** prepare documents in parallel ([#62](https://github.com/mikomiel/knowledge-guard/issues/62)) ([8b46043](https://github.com/mikomiel/knowledge-guard/commit/8b4604314fa71fa35516401aa6aa3fe34bd638b4))
* **search:** leave the most frequent words out of long questions ([#61](https://github.com/mikomiel/knowledge-guard/issues/61)) ([4a6e488](https://github.com/mikomiel/knowledge-guard/commit/4a6e488096947c509b79b7e8e764a20de8ad5409))
