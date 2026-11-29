#!/bin/bash
# Instala o painel do celular na barra do Omarchy.
#   bash painel/install.sh            instala / atualiza
#   bash painel/install.sh --remover  remove
# Seguro para rodar de novo. A versão anterior fica em ~/.local/state/painel-celular/.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
dest="${XDG_CONFIG_HOME:-$HOME/.config}/omarchy/plugins/telefone"
stamp="$(date +%Y%m%d-%H%M%S)"
antes="${XDG_STATE_HOME:-$HOME/.local/state}/painel-celular/antes-$stamp"
arquivos=(BarWidget.qml Panel.qml PhoneIcon.qml manifest.json status.py)

guardar() {
  local alvo="$antes" n=1
  while [[ -e $alvo || -L $alvo ]]; do alvo="$antes-$n"; n=$((n + 1)); done
  mkdir -p "$(dirname "$alvo")"
  mv "$dest" "$alvo"
  echo "versão anterior guardada em $alvo"
}

igual() {
  [[ -d $dest && ! -L $dest ]] || return 1
  local nome
  for nome in "${arquivos[@]}"; do
    cmp -s "$here/$nome" "$dest/$nome" || return 1
  done
  diff -rq "$here/i18n" "$dest/i18n" >/dev/null 2>&1
}

copiar() {
  local nome
  mkdir -p "$dest/i18n"
  for nome in "${arquivos[@]}"; do
    cp -a "$here/$nome" "$dest/$nome"
  done
  cp -a "$here/i18n/." "$dest/i18n/"
}

if [[ ${1:-} == --remover || ${1:-} == --uninstall ]]; then
  [[ -e $dest || -L $dest ]] && guardar && echo "removido"
  exit 0
fi

if igual; then
  echo "já instalado e igual: $dest"
  exit 0
fi
[[ -e $dest || -L $dest ]] && guardar
copiar
echo "instalado em $dest"
echo "Ative na barra: configurações da barra do Omarchy -> widgets -> Celular."
command -v systemctl >/dev/null && ! systemctl --user cat linkmyphone.service >/dev/null 2>&1 \
  && echo "Aviso: o serviço linkmyphone.service não existe; o painel vai mostrar 'Sem sessão'."
exit 0
