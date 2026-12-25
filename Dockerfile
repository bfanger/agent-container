ARG VARIANT=agent

FROM fedora:45 AS agent

ENV TZ=Europe/Amsterdam
ENV PATH="/home/assistant/.local/bin:$PATH:/home/assistant/go/bin:/home/assistant/.vite-plus/env:/home/assistant/.local/share/pnpm/bin"
ENV LANG=en_US.UTF-8
ENV LC_ALL=en_US.UTF-8
ENV MOZ_HEADLESS=1
ENV NEXT_TELEMETRY_DISABLED=1
ENV CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1
ENV LITTLE_CODER_PERMISSION_MODE="accept-all"
ENV BLENDER_HOST="host.docker.internal"
ENV ZSH_COMPDUMP=/home/assistant/.oh-my-zsh/cache/.zcompdump

RUN useradd --home /home/assistant --create-home --shell /usr/bin/zsh assistant

RUN dnf update -y && dnf install -y \
  zsh \
  git \
  fd-find \
  ripgrep \
  langpacks-en \
  tmux \
  ImageMagick libheif \
  pngquant \
  ffmpeg \
  neovim \
  chromium firefox libavif libmanette libsecret harfbuzz-icu libwayland-server hyphen enchant2 gstreamer1-plugin-libav libicu libjpeg-turbo \
  jq \
  nmap openssl socat \
  bind-utils \
  procps-ng psmisc tree \
  zip \
  atop btop \
  poppler-utils \
  plocate \
  valkey valkey-compat-redis \
  perl-JSON-PP \
  python3 python3-pip python3-pillow python3-numpy python3-matplotlib python3-scipy python3-pandas python3-requests python3-pyyaml python3-setuptools \
  sdl2-compat-devel SDL2_image-devel SDL2_ttf-devel \
  gcc-c++ patch file rsync lsof iproute sqlite \
  google-noto-color-emoji-fonts \
  php php-cli php-fpm php-mysqlnd php-pdo php-gd php-xml php-mbstring php-xdebug php-intl php-redis php-json php-bcmath composer \
  && dnf clean all

RUN npm install -g pnpm yarn
RUN mkdir /app && chown assistant:assistant /app

USER assistant
WORKDIR /home/assistant
COPY --chown=assistant:assistant ./home/assistant/.npmrc /home/assistant/.npmrc

# uv (to allow agents to setup python envs)
RUN curl -LsSf https://astral.sh/uv/install.sh | sh
# Mise (also allow agents to install runtimes not part of the container)
RUN curl -Ls https://mise.run | sh
# Install up to date versions of programming runtimes  
RUN \
  mise use -g golang && \
  mise use -g node && \
  mise use -g bun && \
  mise use -g gh 
# Tooling for Go
RUN mise use -g golangci-lint && mise exec golang -- go install github.com/bokwoon95/wgo@latest 
# Oh My Zsh 
RUN curl -fsSL https://raw.githubusercontent.com/ohmyzsh/ohmyzsh/master/tools/install.sh | sh
RUN git clone https://github.com/zsh-users/zsh-autosuggestions ~/.oh-my-zsh/custom/plugins/zsh-autosuggestions
RUN git clone https://github.com/jessarcher/zsh-artisan.git ~/.oh-my-zsh/custom/plugins/artisan
RUN sed -i "s/plugins=(git)/plugins=(git zsh-autosuggestions composer artisan)/g" ~/.zshrc
RUN pnpm completion zsh >> ~/.zshrc
RUN echo "source ~/.config/.zshrc" >> ~/.zshrc
# Herdr
RUN curl -fsSL https://herdr.dev/install.sh | sh
RUN herdr plugin install lucasleon2107/herdr-tab-title-sync --yes \
  && herdr plugin install rohankewal/herdr-nerd-font-tab-name --yes
# Vite Plus
RUN curl -fsSL https://vite.plus | VP_NODE_MANAGER=no bash
# Claude Code
RUN curl -fsSL https://claude.ai/install.sh | bash
# Preinstall Playwright & Agent Browser
RUN npx -y playwright install && npm install -g agent-browser  && if [ "$(uname -m)" != "aarch64" ]; then agent-browser install; fi
# LazyVim
COPY --chown=assistant:assistant ./home/assistant/.config/nvim /home/assistant/.config/nvim
RUN /home/assistant/.config/nvim/neovim-docker-postinstall.sh
# OpenCode
RUN npm install -g @opencode/cli
# Pi Agent
COPY --chown=assistant:assistant ./home/assistant/.pi /home/assistant/.pi
RUN npm install -g @earendil-works/pi-coding-agent \
  && pi install npm:pi-agent-browser \
  && pi install git:github.com/liquos/pi-llama-swap
# little-coder
RUN npm install -g little-coder \
  && mkdir -p ~/.config/little-coder/extensions \
  && ln -s ~/.pi/agent/git/github.com/liquos/pi-llama-swap ~/.config/little-coder/extensions/pi-llama-swap
# Herdr integrations
RUN herdr integration install pi \
  && herdr integration install opencode \
  && herdr integration install claude
# Skills
RUN npx -y skills add herdrdev/herdr --skill herdr -g -y
# MCP preinstall
RUN uvx mcp-for-blender --help

COPY --chown=assistant:assistant ./home/assistant /home/assistant
RUN claude mcp list \
  && config=$(jq '(.userID // error("userID missing")) as $id | .lowerAutoWindowToldTo = [$id] | .lowerAutoWindowAskedOf = [$id] | .lowerAutoWindowAnsweredBy = [$id]' ~/.claude.json) \
  && printf '%s\n' "$config" > ~/.claude.json

RUN zsh -i -c exit 

EXPOSE 80
EXPOSE 3000
EXPOSE 5173
EXPOSE 8000

CMD ["/home/assistant/.config/init.sh"]

FROM agent AS rea
USER root
RUN dnf install -y \
  xorg-x11-server-Xvfb xorg-x11-xauth libX11 libXtst java-25-openjdk-devel \
  gdb rizin strace ltrace wabt yara patchelf clang-tools-extra cmake ccache ninja-build ruff ShellCheck \
  binwalk squashfs-tools upx wireshark-cli \
  wine mingw32-gcc mingw64-gcc cabextract \
  && dnf clean all
ARG GHIDRA_VERSION=12.2
ARG GHIDRA_DATE=20261016
ARG GHIDRA_SHA256=2c2cd776db3c1f6a097ba418922378ac3649cadd5e844a6f5f088ae628a7be67
RUN curl -fsSL "https://github.com/NationalSecurityAgency/ghidra/releases/download/Ghidra_${GHIDRA_VERSION}_build/ghidra_${GHIDRA_VERSION}_PUBLIC_${GHIDRA_DATE}.zip" -o /tmp/ghidra.zip \
  && echo "${GHIDRA_SHA256}  /tmp/ghidra.zip" | sha256sum -c - \
  && unzip -q /tmp/ghidra.zip -d /opt \
  && mv "/opt/ghidra_${GHIDRA_VERSION}_PUBLIC" /opt/ghidra \
  && rm /tmp/ghidra.zip
ENV GHIDRA_INSTALL_DIR=/opt/ghidra
USER assistant
RUN WINEDEBUG=-all xvfb-run -a sh -c 'wineboot --init && wineserver --wait'
RUN mise use -g zig
RUN npm install -g rea-agents && rea setup --yes --all-detected

FROM ${VARIANT} AS final

ARG UPDATE_ID=0
USER root
RUN dnf update -y && dnf clean all
USER assistant
RUN claude --update && pi update --all && /home/assistant/.local/bin/mise up
