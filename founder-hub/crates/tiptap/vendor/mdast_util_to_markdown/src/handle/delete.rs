use super::Handle;
use crate::state::{Info, State};
use alloc::format;
use markdown::{
    mdast::{Delete, Node},
    message::Message,
};

impl Handle for Delete {
    fn handle(
        &self,
        state: &mut State,
        info: &Info,
        _parent: Option<&Node>,
        node: &Node,
    ) -> Result<alloc::string::String, Message> {
        let content = state.container_phrasing(node, info)?;
        Ok(format!("~~{}~~", content))
    }
}
